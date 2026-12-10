package api

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/luzyver/lzvr-avion/internal/auth"
	"github.com/luzyver/lzvr-avion/internal/store"
)

const (
	cookieName = "avion_session"
	sessionTTL = 7 * 24 * time.Hour

	loginWindow   = 15 * time.Minute
	loginFailures = 10
)

var usernameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,31}$`)

// limiter counts failed logins per client address.
type limiter struct {
	mu    sync.Mutex
	fails map[string][]time.Time
}

func (l *limiter) blocked(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.recent(ip)) >= loginFailures
}

func (l *limiter) fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.fails == nil {
		l.fails = map[string][]time.Time{}
	}
	l.fails[ip] = append(l.recent(ip), time.Now())
}

func (l *limiter) reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, ip)
}

// recent drops the failures that have aged out and returns the rest.
func (l *limiter) recent(ip string) []time.Time {
	kept := l.fails[ip][:0]
	for _, t := range l.fails[ip] {
		if time.Since(t) < loginWindow {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(l.fails, ip)
	} else {
		l.fails[ip] = kept
	}
	return kept
}

func (s *Server) currentUser(r *http.Request) (store.Admin, error) {
	c, err := r.Cookie(cookieName)
	if err != nil || c.Value == "" {
		return store.Admin{}, store.ErrNotFound
	}
	hash := auth.HashToken(c.Value)
	u, err := s.Store.SessionAdmin(r.Context(), hash)
	if err != nil {
		return store.Admin{}, err
	}
	// A mailbox admin has no password of its own: it is signed in only for as long as
	// the mailbox session that came with it, so whatever ends that one ends this too.
	// The mailbox itself is asked every time, so a session that slipped past a
	// deactivation or a deletion still opens nothing.
	if isMailboxAdmin(u.Username) {
		if sess := s.mail.get(hash); sess == nil || sess.email != u.Username {
			return store.Admin{}, store.ErrNotFound
		}
		b, err := s.Store.MailboxByEmail(r.Context(), u.Username)
		if err != nil {
			return store.Admin{}, err
		}
		if !b.Active {
			return store.Admin{}, store.ErrNotFound
		}
	}
	return u, nil
}

// isMailboxAdmin tells an admin account that belongs to a mailbox: its name is the
// address, and its password is the mailbox's, checked by the mail server.
func isMailboxAdmin(name string) bool {
	return strings.Contains(name, "@")
}

func secure(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

func (s *Server) setCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: secure(r),
	})
}

type sessionUser struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

func (s *Server) sessionBody(u *store.Admin) map[string]any {
	body := map[string]any{
		"user": nil, "mailbox": nil, "demo": s.Demo, "minPassword": auth.MinPasswordLen,
		"webmail": s.IMAP != nil, "maxMessage": s.maxMessage(),
	}
	if u != nil {
		body["mailHost"] = s.MailHost
		body["user"] = sessionUser{u.ID, u.Username}
	}
	return body
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	body := s.sessionBody(nil)
	if u, err := s.currentUser(r); err == nil {
		body = s.sessionBody(&u)
	}
	if sess := s.currentMailbox(r); sess != nil {
		mailbox := s.mailboxBody(r, sess)
		mailbox["user"] = body["user"]
		body = mailbox
	}
	writeJSON(w, http.StatusOK, body)
}

// dummyHash is verified when the username does not exist, so that an unknown name
// takes as long to refuse as a wrong password.
var dummyHash = sync.OnceValue(func() string {
	h, _ := auth.HashPassword("avion-dummy-password")
	return h
})

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username, Password string }
	if !readJSON(w, r, &in) {
		return
	}
	ip := clientIP(r)
	if s.limiter.blocked(ip) {
		writeErr(w, http.StatusTooManyRequests, "Too many sign-in attempts. Try again in 15 minutes.")
		return
	}
	name := strings.ToLower(strings.TrimSpace(in.Username))
	// An address is always checked as a mailbox, by the mail server; when that mailbox
	// is an admin too, loginMailbox opens the panel along with the mail.
	if strings.Contains(name, "@") {
		s.loginMailbox(w, r, name, in.Password, ip)
		return
	}
	u, err := s.Store.AdminByName(r.Context(), name)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		fail(w, err)
		return
	}
	hash := u.PasswordHash
	if err != nil {
		hash = dummyHash()
	}
	ok, _ := auth.VerifyPassword(hash, in.Password)
	if err != nil || !ok {
		s.limiter.fail(ip)
		s.auditAs(r, name, "login.failed", name, "")
		writeErr(w, http.StatusUnauthorized, "Incorrect username or password")
		return
	}
	s.limiter.reset(ip)
	token, tokenHash, err := auth.NewToken()
	if err != nil {
		fail(w, err)
		return
	}
	s.Store.PurgeSessions(r.Context())
	if err := s.Store.CreateSession(r.Context(), tokenHash, u.ID, time.Now().Add(sessionTTL)); err != nil {
		fail(w, err)
		return
	}
	s.setCookie(w, r, token, int(sessionTTL.Seconds()))
	s.auditAs(r, u.Username, "login", u.Username, "")
	writeJSON(w, http.StatusOK, s.sessionBody(&u))
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		s.Store.DeleteSession(r.Context(), auth.HashToken(c.Value))
		s.mail.remove(auth.HashToken(c.Value))
	}
	s.setCookie(w, r, "", -1)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// checkPassword answers 400 and returns false when pw is too short or too long to accept.
// Lengths count characters, not bytes, so the limits match what the browser enforces.
func checkPassword(w http.ResponseWriter, pw string) bool {
	n := utf8.RuneCountInString(pw)
	if n < auth.MinPasswordLen {
		bad(w, fmt.Sprintf("Password must be at least %d characters long", auth.MinPasswordLen))
		return false
	}
	if n > auth.MaxPasswordLen {
		bad(w, "Password is too long")
		return false
	}
	return true
}

func (s *Server) handleOwnPassword(w http.ResponseWriter, r *http.Request) {
	var in struct{ Current, Password string }
	if !readJSON(w, r, &in) {
		return
	}
	u := me(r)
	if isMailboxAdmin(u.Username) {
		bad(w, "This account uses the mailbox password. Change it in webmail settings.")
		return
	}
	if ok, _ := auth.VerifyPassword(u.PasswordHash, in.Current); !ok {
		bad(w, "Incorrect current password")
		return
	}
	if !checkPassword(w, in.Password) {
		return
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		fail(w, err)
		return
	}
	if err := s.Store.SetAdminPassword(r.Context(), u.ID, hash); err != nil {
		fail(w, err)
		return
	}
	// Sign out everywhere else, keep this browser in.
	s.Store.DeleteAdminSessions(r.Context(), u.ID)
	token, tokenHash, err := auth.NewToken()
	if err == nil {
		err = s.Store.CreateSession(r.Context(), tokenHash, u.ID, time.Now().Add(sessionTTL))
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.setCookie(w, r, token, int(sessionTTL.Seconds()))
	s.audit(r, "admin.password", u.Username, "Changed own password")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAdmins(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListAdmins(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"admins": list})
}

func (s *Server) handleAdminCreate(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username, Password string }
	if !readJSON(w, r, &in) {
		return
	}
	name := strings.ToLower(strings.TrimSpace(in.Username))
	// A mailbox address becomes an admin without a password of its own: its owner
	// signs in with the mailbox password and gets the panel along with the mail.
	hash := ""
	if isMailboxAdmin(name) {
		// Held against a deletion of that mailbox running at the same moment.
		s.mailboxMu.Lock()
		defer s.mailboxMu.Unlock()
		if _, err := s.Store.MailboxByEmail(r.Context(), name); errors.Is(err, store.ErrNotFound) || len(name) > 64 {
			bad(w, "No mailbox exists on this server for "+name)
			return
		} else if err != nil {
			fail(w, err)
			return
		}
	} else {
		if !usernameRe.MatchString(name) {
			bad(w, "Use 2 to 32 characters for the username. Lowercase letters, digits, periods, hyphens, and underscores are allowed.")
			return
		}
		if !checkPassword(w, in.Password) {
			return
		}
		var err error
		if hash, err = auth.HashPassword(in.Password); err != nil {
			fail(w, err)
			return
		}
	}
	id, err := s.Store.CreateAdmin(r.Context(), name, hash)
	if errors.Is(err, store.ErrExists) {
		writeErr(w, http.StatusConflict, "Username "+name+" is already taken")
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.audit(r, "admin.create", name, "")
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

func (s *Server) handleAdminPassword(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in struct{ Password string }
	if !readJSON(w, r, &in) {
		return
	}
	if id == me(r).ID {
		bad(w, "Use Change my password to update your own account")
		return
	}
	target, err := s.Store.AdminByID(r.Context(), id)
	if err != nil {
		fail(w, err)
		return
	}
	if isMailboxAdmin(target.Username) {
		bad(w, "This account uses the mailbox password. Use mailbox recovery.")
		return
	}
	if !checkPassword(w, in.Password) {
		return
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		fail(w, err)
		return
	}
	if err := s.Store.SetAdminPassword(r.Context(), id, hash); err != nil {
		fail(w, err)
		return
	}
	s.Store.DeleteAdminSessions(r.Context(), id)
	s.audit(r, "admin.password", target.Username, "Reset by another admin")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAdminDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if id == me(r).ID {
		bad(w, "You cannot delete your own account")
		return
	}
	target, err := s.Store.AdminByID(r.Context(), id)
	if err != nil {
		fail(w, err)
		return
	}
	if err := s.Store.DeleteAdmin(r.Context(), id); err != nil {
		fail(w, err)
		return
	}
	s.audit(r, "admin.delete", target.Username, "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
