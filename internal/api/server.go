// Package api is Avion's HTTP side: the JSON API under /api/ and the embedded UI.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/luzyver/lzvr-avion/internal/checks"
	"github.com/luzyver/lzvr-avion/internal/store"
	"github.com/luzyver/lzvr-avion/internal/system"
	"github.com/luzyver/lzvr-avion/internal/webmail"
)

type Server struct {
	Store    store.Store
	Mail     system.Mail
	Checks   checks.Checker
	UI       fs.FS  // built frontend; nil shows a plain notice instead
	MailHost string // shown in the UI
	Demo     bool

	// The webmail. IMAP nil turns it off: mailbox owners then cannot sign in.
	IMAP       *webmail.Config
	Sender     webmail.Sender
	MaxMessage int64 // bytes; 0 means DefaultMaxMessage

	mailboxMu sync.Mutex
	limiter   limiter
	mail      mailSessions

	statusMu     sync.Mutex
	status       []checks.Check
	statusDomain string
	statusAt     time.Time
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	user := func(h http.HandlerFunc) http.Handler { return s.requireUser(h) }

	mux.HandleFunc("GET /api/session", s.handleSession)
	mux.HandleFunc("POST /api/login", s.handleLogin)
	mux.HandleFunc("POST /api/recover", s.handleRecover)
	mux.HandleFunc("POST /api/logout", s.handleLogout)
	mux.Handle("PUT /api/account/password", user(s.handleOwnPassword))

	mux.Handle("GET /api/status", user(s.handleStatus))

	mux.Handle("GET /api/domains", user(s.handleDomains))
	mux.Handle("POST /api/domains", user(s.handleDomainCreate))
	mux.Handle("DELETE /api/domains/{id}", user(s.handleDomainDelete))

	mux.Handle("GET /api/mailboxes", user(s.handleMailboxes))
	mux.Handle("POST /api/mailboxes", user(s.handleMailboxCreate))
	mux.Handle("GET /api/mailboxes/{id}", user(s.handleMailbox))
	mux.Handle("POST /api/mailboxes/{id}/recovery", user(s.handleRecoveryRequest))
	mux.Handle("PUT /api/mailboxes/{id}/active", user(s.handleMailboxActive))
	mux.Handle("DELETE /api/mailboxes/{id}", user(s.handleMailboxDelete))

	mux.Handle("GET /api/aliases", user(s.handleAliases))
	mux.Handle("POST /api/aliases", user(s.handleAliasCreate))
	mux.Handle("DELETE /api/aliases/{id}", user(s.handleAliasDelete))

	mux.Handle("GET /api/admins", user(s.handleAdmins))
	mux.Handle("POST /api/admins", user(s.handleAdminCreate))
	mux.Handle("PUT /api/admins/{id}/password", user(s.handleAdminPassword))
	mux.Handle("DELETE /api/admins/{id}", user(s.handleAdminDelete))

	mux.Handle("GET /api/audit", user(s.handleAudit))

	box := func(h http.HandlerFunc) http.Handler { return s.requireMailbox(h) }
	mux.Handle("GET /api/mail/folders", box(s.handleMailFolders))
	mux.Handle("POST /api/mail/folders", box(s.handleMailFolderCreate))
	mux.Handle("PUT /api/mail/folders", box(s.handleMailFolderRename))
	mux.Handle("DELETE /api/mail/folders", box(s.handleMailFolderDelete))
	mux.Handle("POST /api/mail/folders/empty", box(s.handleMailFolderEmpty))
	mux.Handle("GET /api/mail/messages", box(s.handleMailMessages))
	mux.Handle("GET /api/mail/message", box(s.handleMailMessage))
	mux.Handle("GET /api/mail/message/html", box(s.handleMailHTML))
	mux.Handle("GET /api/mail/message/part", box(s.handleMailPart))
	mux.Handle("GET /api/mail/message/raw", box(s.handleMailRaw))
	mux.Handle("POST /api/mail/messages/flags", box(s.handleMailFlags))
	mux.Handle("POST /api/mail/messages/move", box(s.handleMailMove))
	mux.Handle("POST /api/mail/messages/delete", box(s.handleMailDelete))
	mux.Handle("POST /api/mail/send", box(s.handleMailSend))
	mux.Handle("POST /api/mail/draft", box(s.handleMailDraft))
	mux.Handle("GET /api/mail/prefs", box(s.handleMailPrefs))
	mux.Handle("PUT /api/mail/prefs", box(s.handleMailPrefsSave))
	mux.Handle("GET /api/mail/contacts", box(s.handleMailContacts))
	mux.Handle("POST /api/mail/contacts", box(s.handleMailContactCreate))
	mux.Handle("PUT /api/mail/contacts/{id}", box(s.handleMailContactUpdate))
	mux.Handle("DELETE /api/mail/contacts/{id}", box(s.handleMailContactDelete))
	mux.Handle("PUT /api/mail/password", box(s.handleMailPassword))

	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusNotFound, "Not found")
	})
	mux.Handle("/", s.ui())
	return s.guard(mux)
}

// guard sets the security headers and refuses cross-site writes: every non-GET API call
// must carry X-Avion: 1, which a plain HTML form or cross-origin fetch cannot send
// without a CORS preflight that we never answer.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
			if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-Avion") != "1" {
				writeErr(w, http.StatusForbidden, "The X-Avion header is required")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

type ctxKey int

const userKey ctxKey = 0

func (s *Server) requireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, err := s.currentUser(r)
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "Please sign in")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey, u)))
	})
}

// me is the signed-in admin of a request that passed requireUser.
func me(r *http.Request) store.Admin {
	u, _ := r.Context().Value(userKey).(store.Admin)
	return u
}

// ui serves the embedded single-page app; unknown paths get index.html so that client
// routes survive a reload.
func (s *Server) ui() http.Handler {
	if s.UI == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Write([]byte("Avion: Build the UI by running npm run build in web/."))
		})
	}
	files := http.FileServerFS(s.UI)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p == "" {
			p = "index.html"
		}
		if info, err := fs.Stat(s.UI, p); err != nil || info.IsDir() {
			index, err := fs.ReadFile(s.UI, "index.html")
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			w.Write(index)
			return
		}
		if strings.HasPrefix(p, "_app/immutable/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}

// audit records what the signed-in admin just did. A failure to record is logged, not
// returned: the change itself already happened.
func (s *Server) audit(r *http.Request, action, target, detail string) {
	s.auditAs(r, me(r).Username, action, target, detail)
}

func (s *Server) auditAs(r *http.Request, actor, action, target, detail string) {
	// The columns are this wide; a login attempt can carry any name.
	err := s.Store.AddAudit(r.Context(), store.AuditEntry{
		Actor: clip(actor, 64), Action: action, Target: clip(target, 255), Detail: clip(detail, 500), IP: clientIP(r),
	})
	if err != nil {
		log.Printf("audit %s %s: %v", action, target, err)
	}
}

// clientIP is the peer address, or the last X-Forwarded-For entry when the peer is a
// proxy we trust: loopback or a private address, which is where the reverse proxy reaches us from.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsLoopback() || ip.IsPrivate()) {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			if last := strings.TrimSpace(parts[len(parts)-1]); net.ParseIP(last) != nil {
				return last
			}
		}
	}
	return host
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// fail answers a store or system error: 404 and 409 for the two expected ones, 500 and
// a log line for the rest.
func fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "Not found")
	case errors.Is(err, store.ErrExists):
		writeErr(w, http.StatusConflict, "Already exists")
	default:
		log.Printf("error: %v", err)
		writeErr(w, http.StatusInternalServerError, "A server error occurred. See the Avion logs.")
	}
}

func bad(w http.ResponseWriter, msg string) { writeErr(w, http.StatusBadRequest, msg) }

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
	if err != nil {
		bad(w, "Request body is too large")
		return false
	}
	if err := json.Unmarshal(body, v); err != nil {
		bad(w, "Request body is not valid JSON")
		return false
	}
	return true
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusNotFound, "Not found")
		return 0, false
	}
	return id, true
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	s.statusMu.Lock()
	defer s.statusMu.Unlock()
	if s.status == nil || time.Since(s.statusAt) > 2*time.Minute {
		domain := ""
		if ds, err := s.Store.ListDomains(r.Context()); err == nil && len(ds) > 0 {
			domain = ds[0].Name
		}
		// Not the request's context: a closed tab must not leave a half-checked band cached.
		s.status, s.statusAt = s.Checks.Run(context.WithoutCancel(r.Context()), domain), time.Now()
		s.statusDomain = domain
	}
	writeJSON(w, http.StatusOK, map[string]any{"checks": s.status, "domain": s.statusDomain, "at": s.statusAt})
}
