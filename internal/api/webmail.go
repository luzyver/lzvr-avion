package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/luzyver/lzvr-avion/internal/auth"
	"github.com/luzyver/lzvr-avion/internal/store"
	"github.com/luzyver/lzvr-avion/internal/webmail"
)

// The webmail: a mailbox owner signs in with the address and its password and gets
// that mailbox only. Admins have no way in here; their session is a different kind.
// The one bridge is a mailbox that was made an admin: its owner gets both sessions
// from the one sign-in (see isMailboxAdmin).

const (
	mailIdle       = 12 * time.Hour   // a session nobody used this long is closed
	mailRest       = 10 * time.Minute // an IMAP connection idle this long is closed
	mailPerAddress = 5                // sessions per mailbox; Dovecot limits connections per user
	mailPageSize   = 50

	// DefaultMaxMessage is the size limit of a message written in the panel.
	DefaultMaxMessage = 10 << 20
)

// mailSession is a signed-in mailbox owner. It lives in memory only, because it holds
// the password the IMAP connection needs: a restart signs everybody out.
type mailSession struct {
	email string
	acct  *webmail.Account
	seen  time.Time
}

type mailSessions struct {
	mu    sync.Mutex
	m     map[string]*mailSession // by token hash
	swept time.Time
}

func (ms *mailSessions) get(hash string) *mailSession {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	ms.sweep()
	sess := ms.m[hash]
	if sess != nil {
		sess.seen = time.Now()
	}
	return sess
}

// sweep closes what went quiet; it runs at most once a minute, on a request.
func (ms *mailSessions) sweep() {
	if time.Since(ms.swept) < time.Minute {
		return
	}
	ms.swept = time.Now()
	for hash, sess := range ms.m {
		if time.Since(sess.seen) > mailIdle {
			delete(ms.m, hash)
			go sess.acct.Close()
			continue
		}
		go sess.acct.Rest(mailRest)
	}
}

func (ms *mailSessions) add(hash string, sess *mailSession) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if ms.m == nil {
		ms.m = map[string]*mailSession{}
	}
	sess.seen = time.Now()
	// Over the limit, the session used longest ago makes room.
	for {
		var oldest string
		n := 0
		for h, other := range ms.m {
			if other.email != sess.email {
				continue
			}
			n++
			if oldest == "" || other.seen.Before(ms.m[oldest].seen) {
				oldest = h
			}
		}
		if n < mailPerAddress {
			break
		}
		go ms.m[oldest].acct.Close()
		delete(ms.m, oldest)
	}
	ms.m[hash] = sess
}

func (ms *mailSessions) remove(hash string) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if sess := ms.m[hash]; sess != nil {
		delete(ms.m, hash)
		go sess.acct.Close()
	}
}

// drop signs a mailbox out everywhere, except in the session to keep.
func (ms *mailSessions) drop(email, keep string) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	for hash, sess := range ms.m {
		if sess.email == email && hash != keep {
			delete(ms.m, hash)
			go sess.acct.Close()
		}
	}
}

const mailKey ctxKey = 1

func (s *Server) currentMailbox(r *http.Request) *mailSession {
	c, err := r.Cookie(cookieName)
	if err != nil || c.Value == "" {
		return nil
	}
	return s.mail.get(auth.HashToken(c.Value))
}

func (s *Server) requireMailbox(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess := s.currentMailbox(r)
		if sess == nil {
			writeErr(w, http.StatusUnauthorized, "Please sign in")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), mailKey, sess)))
	})
}

// box is the signed-in mailbox of a request that passed requireMailbox.
func box(r *http.Request) *mailSession {
	sess, _ := r.Context().Value(mailKey).(*mailSession)
	return sess
}

type sessionMailbox struct {
	Email string `json:"email"`
	Name  string `json:"name"`
}

func (s *Server) mailboxBody(r *http.Request, sess *mailSession) map[string]any {
	body := s.sessionBody(nil)
	body["mailHost"] = s.MailHost
	prefs, _ := s.Store.MailPrefs(r.Context(), sess.email)
	body["mailbox"] = sessionMailbox{sess.email, prefs.Name}
	return body
}

func (s *Server) maxMessage() int64 {
	if s.MaxMessage > 0 {
		return s.MaxMessage
	}
	return DefaultMaxMessage
}

// loginMailbox is the sign-in of a name with an @ in it. The password is checked by
// the IMAP server itself, so the panel accepts exactly what a mail app would.
func (s *Server) loginMailbox(w http.ResponseWriter, r *http.Request, email, password, ip string) {
	refuse := func() {
		s.limiter.fail(ip)
		s.auditAs(r, email, "login.failed", email, "mailbox")
		writeErr(w, http.StatusUnauthorized, "Incorrect username or password")
	}
	b, err := s.Store.MailboxByEmail(r.Context(), email)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		fail(w, err)
		return
	}
	if s.IMAP == nil || err != nil || !b.Active {
		auth.VerifyPassword(dummyHash(), password)
		refuse()
		return
	}
	acct, err := webmail.Login(*s.IMAP, email, password)
	if errors.Is(err, webmail.ErrAuth) {
		refuse()
		return
	}
	if err != nil {
		log.Printf("login mailbox %s: %v", email, err)
		writeErr(w, http.StatusBadGateway, "Could not reach the mail server. Try again shortly.")
		return
	}
	s.limiter.reset(ip)
	token, tokenHash, err := auth.NewToken()
	if err != nil {
		acct.Close()
		fail(w, err)
		return
	}
	sess := &mailSession{email: email, acct: acct}
	s.mail.add(tokenHash, sess)
	// The mail server took a while to answer, and the mailbox may have been deactivated
	// or deleted meanwhile. Whoever did that dropped the sessions it could see; this one
	// is visible from here on, so looking again now leaves no gap between the two. The
	// ID is compared as well: the address may have been deleted and handed to somebody
	// else, and the password just checked belonged to the mailbox read before.
	if now, err := s.Store.MailboxByEmail(r.Context(), email); err != nil || !now.Active || now.ID != b.ID {
		s.mail.remove(tokenHash)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			fail(w, err)
			return
		}
		refuse()
		return
	}
	body := s.mailboxBody(r, sess)
	detail := "mailbox"
	// A mailbox that is an admin too gets the panel under the same cookie.
	if u, err := s.Store.AdminByName(r.Context(), email); err == nil {
		s.Store.PurgeSessions(r.Context())
		if err := s.Store.CreateSession(r.Context(), tokenHash, u.ID, time.Now().Add(sessionTTL)); err != nil {
			s.mail.remove(tokenHash)
			fail(w, err)
			return
		}
		body["user"] = sessionUser{u.ID, u.Username}
		detail = "Mailbox and admin"
	} else if !errors.Is(err, store.ErrNotFound) {
		s.mail.remove(tokenHash)
		fail(w, err)
		return
	}
	s.setCookie(w, r, token, int(sessionTTL.Seconds()))
	s.auditAs(r, email, "login", email, detail)
	writeJSON(w, http.StatusOK, body)
}

// mailFail answers an error from the mail side.
func (s *Server) mailFail(w http.ResponseWriter, r *http.Request, err error) {
	var inv webmail.Invalid
	var rej webmail.Rejected
	switch {
	case errors.As(err, &inv):
		bad(w, string(inv))
	case errors.Is(err, webmail.ErrNotFound):
		writeErr(w, http.StatusNotFound, "This message or folder no longer exists")
	case errors.Is(err, webmail.ErrTooLarge):
		writeErr(w, http.StatusRequestEntityTooLarge, "This message is too large to open in the panel. Open it in a mail app.")
	case errors.Is(err, webmail.ErrAuth):
		// The password changed under this session.
		if c, err := r.Cookie(cookieName); err == nil {
			s.mail.remove(auth.HashToken(c.Value))
		}
		writeErr(w, http.StatusUnauthorized, "Your session has ended. Please sign in again.")
	case errors.As(err, &rej):
		writeErr(w, http.StatusBadGateway, "The mail server rejected this message: "+clip(rej.Error(), 300))
	case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrExists):
		fail(w, err)
	default:
		log.Printf("webmail %s: %v", box(r).email, err)
		writeErr(w, http.StatusBadGateway, "The mail server did not respond. Try again shortly.")
	}
}

type msgRef struct {
	Folder string `json:"folder"`
	UID    uint32 `json:"uid"`
}

// queryRef reads ?folder=&uid= of a request about one message.
func queryRef(w http.ResponseWriter, r *http.Request) (msgRef, bool) {
	q := r.URL.Query()
	uid, err := strconv.ParseUint(q.Get("uid"), 10, 32)
	if err != nil || uid == 0 || q.Get("folder") == "" {
		bad(w, "The folder and uid fields are required")
		return msgRef{}, false
	}
	return msgRef{q.Get("folder"), uint32(uid)}, true
}

// ---- folders ----

func (s *Server) handleMailFolders(w http.ResponseWriter, r *http.Request) {
	list, err := box(r).acct.Folders()
	if err != nil {
		s.mailFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"folders": list})
}

func (s *Server) handleMailFolderCreate(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name string }
	if !readJSON(w, r, &in) {
		return
	}
	if err := box(r).acct.CreateFolder(in.Name); err != nil {
		s.mailFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]bool{"ok": true})
}

func (s *Server) handleMailFolderRename(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name, To string }
	if !readJSON(w, r, &in) {
		return
	}
	if err := box(r).acct.RenameFolder(in.Name, in.To); err != nil {
		s.mailFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleMailFolderDelete(w http.ResponseWriter, r *http.Request) {
	if err := box(r).acct.DeleteFolder(r.URL.Query().Get("name")); err != nil {
		s.mailFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleMailFolderEmpty(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name string }
	if !readJSON(w, r, &in) {
		return
	}
	if err := box(r).acct.Empty(in.Name); err != nil {
		s.mailFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- reading ----

func (s *Server) handleMailMessages(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	folder := q.Get("folder")
	if folder == "" {
		folder = "INBOX"
	}
	page, _ := strconv.Atoi(q.Get("page"))
	page = min(max(page, 1), 100000)
	list, err := box(r).acct.ListFiltered(folder, page, mailPageSize, clip(strings.TrimSpace(q.Get("q")), 200), q.Get("filter"))
	if err != nil {
		s.mailFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": list.Messages, "total": list.Total, "page": page, "pageSize": mailPageSize})
}

func (s *Server) handleMailMessage(w http.ResponseWriter, r *http.Request) {
	ref, ok := queryRef(w, r)
	if !ok {
		return
	}
	msg, err := box(r).acct.Get(ref.Folder, ref.UID)
	if err != nil {
		s.mailFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"message": msg})
}

// The HTML body is a page of its own, shown in a frame. Mail is written by strangers:
// the frame runs no script, and loads pictures from the internet only when the owner
// asked for them (images=1), because fetching one tells the sender the mail was read.
func (s *Server) handleMailHTML(w http.ResponseWriter, r *http.Request) {
	ref, ok := queryRef(w, r)
	if !ok {
		return
	}
	fragment, err := box(r).acct.HTML(ref.Folder, ref.UID)
	if err != nil {
		s.mailFail(w, r, err)
		return
	}
	fragment = webmail.EmbedCID(fragment, func(cid string) string {
		return "/api/mail/message/part?" + url.Values{
			"folder": {ref.Folder}, "uid": {strconv.FormatUint(uint64(ref.UID), 10)}, "cid": {cid},
		}.Encode()
	})
	img := "img-src 'self' data:"
	if r.URL.Query().Get("images") == "1" {
		img += " https: http:"
	}
	const sandbox = "sandbox allow-same-origin allow-popups allow-popups-to-escape-sandbox"
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; "+img+"; "+sandbox+"; frame-ancestors 'self'")
	io.WriteString(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><base target="_blank">`+
		`<style>html{font:15px/1.5 system-ui,sans-serif;color:#14254a;background:#fff}`+
		`body{margin:0;display:flow-root;overflow-wrap:anywhere}img{max-width:100%;height:auto}`+
		`table{max-width:100%}a{color:#1f4fa3}blockquote{margin:0 0 0 12px;padding-left:12px;border-left:1px solid #d8deeb;color:#55627f}</style>`+
		`</head><body>`+fragment+`</body></html>`)
}

// inlineTypes are the pictures a message may show; everything else is a download.
var inlineTypes = []string{"image/png", "image/jpeg", "image/gif", "image/webp"}

func (s *Server) handleMailPart(w http.ResponseWriter, r *http.Request) {
	ref, ok := queryRef(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	id, _ := strconv.Atoi(q.Get("id"))
	part, err := box(r).acct.Part(ref.Folder, ref.UID, id, q.Get("cid"))
	if err != nil {
		s.mailFail(w, r, err)
		return
	}
	h := w.Header()
	if q.Get("cid") != "" && slices.Contains(inlineTypes, part.Type) {
		h.Set("Content-Type", part.Type)
	} else {
		download(h, part.Name)
	}
	h.Set("Content-Length", strconv.Itoa(len(part.Data)))
	w.Write(part.Data)
}

// download makes the browser save the answer as a file instead of showing it.
func download(h http.Header, name string) {
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`\/:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name)
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
}

func (s *Server) handleMailRaw(w http.ResponseWriter, r *http.Request) {
	ref, ok := queryRef(w, r)
	if !ok {
		return
	}
	raw, err := box(r).acct.Raw(ref.Folder, ref.UID)
	if err != nil {
		s.mailFail(w, r, err)
		return
	}
	download(w.Header(), fmt.Sprintf("message-%d.eml", ref.UID))
	w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
	w.Write(raw)
}

// ---- organising ----

type bulkIn struct {
	Folder string   `json:"folder"`
	UIDs   []uint32 `json:"uids"`
	Flag   string   `json:"flag"`
	On     bool     `json:"on"`
	To     string   `json:"to"`
}

func readBulk(w http.ResponseWriter, r *http.Request) (bulkIn, bool) {
	var in bulkIn
	if !readJSON(w, r, &in) {
		return in, false
	}
	if in.Folder == "" || len(in.UIDs) == 0 || len(in.UIDs) > 1000 || slices.Contains(in.UIDs, 0) {
		bad(w, "Select a folder and at least one message")
		return in, false
	}
	return in, true
}

func (s *Server) handleMailFlags(w http.ResponseWriter, r *http.Request) {
	in, ok := readBulk(w, r)
	if !ok {
		return
	}
	if err := box(r).acct.SetFlags(in.Folder, in.UIDs, in.Flag, in.On); err != nil {
		s.mailFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleMailMove(w http.ResponseWriter, r *http.Request) {
	in, ok := readBulk(w, r)
	if !ok {
		return
	}
	if in.To == "" {
		bad(w, "Select a destination folder")
		return
	}
	if err := box(r).acct.Move(in.Folder, in.UIDs, in.To); err != nil {
		s.mailFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleMailDelete(w http.ResponseWriter, r *http.Request) {
	in, ok := readBulk(w, r)
	if !ok {
		return
	}
	if err := box(r).acct.Delete(in.Folder, in.UIDs); err != nil {
		s.mailFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- writing ----

// composeIn is the "data" field of a send or draft request; the files come beside it
// as "file" parts of the same form.
type composeIn struct {
	To, Cc, Bcc string
	Subject     string
	Text, HTML  string
	InReplyTo   string
	References  []string
	Answered    *msgRef // the message this answers: marked answered once sent
	Draft       *msgRef // the draft this replaces: removed once sent or saved again
	Keep        *struct {
		msgRef
		IDs []int `json:"ids"`
	} // attachments taken over from an existing message (forward, or editing a draft)
}

// msgID cleans a Message-ID the client passed back; "" when it cannot be one.
func msgID(s string) string {
	s = strings.Trim(strings.TrimSpace(s), "<>")
	if s == "" || len(s) > 250 || strings.ContainsAny(s, " \t\r\n<>") {
		return ""
	}
	return s
}

func oneLine(s string, n int) string {
	return clip(strings.Join(strings.Fields(s), " "), n)
}

// readCompose reads a send or draft request into a message. With strict, recipients
// are required and must all be readable; a draft may be half-written.
func (s *Server) readCompose(w http.ResponseWriter, r *http.Request, strict bool) (*webmail.Outgoing, composeIn, bool) {
	var in composeIn
	sess := box(r)
	limit := s.maxMessage()
	r.Body = http.MaxBytesReader(w, r.Body, limit+1<<20)
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeErr(w, http.StatusRequestEntityTooLarge, s.tooBig())
		} else {
			bad(w, "Could not read the request body")
		}
		return nil, in, false
	}
	defer r.MultipartForm.RemoveAll()
	if err := json.Unmarshal([]byte(r.FormValue("data")), &in); err != nil {
		bad(w, "Request body is not valid JSON")
		return nil, in, false
	}

	prefs, err := s.Store.MailPrefs(r.Context(), sess.email)
	if err != nil {
		fail(w, err)
		return nil, in, false
	}
	o := &webmail.Outgoing{
		From:    webmail.Addr{Name: prefs.Name, Email: sess.email},
		Subject: oneLine(in.Subject, 500),
		Text:    in.Text,
	}
	for _, f := range []struct {
		raw string
		dst *[]webmail.Addr
	}{{in.To, &o.To}, {in.Cc, &o.Cc}, {in.Bcc, &o.Bcc}} {
		list, err := webmail.ParseAddrs(f.raw)
		if err != nil {
			if strict {
				s.mailFail(w, r, err)
				return nil, in, false
			}
			list = nil // a draft keeps what can be read
		}
		*f.dst = list
	}
	if n := len(o.Recipients()); strict && n == 0 {
		bad(w, "Enter at least one recipient address")
		return nil, in, false
	} else if n > webmail.MaxRecipients {
		bad(w, fmt.Sprintf("A message can have up to %d recipients", webmail.MaxRecipients))
		return nil, in, false
	}
	if in.HTML != "" {
		o.HTML = webmail.CleanOutgoing(in.HTML)
		if strings.TrimSpace(o.Text) == "" {
			o.Text = webmail.HTMLText(o.HTML)
		}
	}
	o.InReplyTo = msgID(in.InReplyTo)
	for _, ref := range in.References {
		if id := msgID(ref); id != "" && len(o.References) < 30 {
			o.References = append(o.References, id)
		}
	}

	var size int64
	count := len(r.MultipartForm.File["file"])
	if in.Keep != nil {
		count += len(in.Keep.IDs)
	}
	if count > 64 {
		bad(w, "A message can have up to 64 attachments.")
		return nil, in, false
	}
	for _, fh := range r.MultipartForm.File["file"] {
		if fh.Size > limit-size {
			writeErr(w, 413, s.tooBig())
			return nil, in, false
		}
		size += fh.Size
	}
	if in.Keep != nil && len(in.Keep.IDs) > 0 {
		if in.Keep.UID == 0 || in.Keep.Folder == "" {
			bad(w, "The source message is invalid.")
			return nil, in, false
		}
		seen := map[int]bool{}
		for _, id := range in.Keep.IDs {
			if id <= 0 || seen[id] {
				bad(w, "An attachment ID is invalid or appears more than once.")
				return nil, in, false
			}
			seen[id] = true
		}
		files, err := sess.acct.Files(in.Keep.Folder, in.Keep.UID, in.Keep.IDs, limit-size)
		if errors.Is(err, webmail.ErrTooLarge) {
			writeErr(w, 413, s.tooBig())
			return nil, in, false
		}
		if err != nil {
			s.mailFail(w, r, err)
			return nil, in, false
		}
		o.Files = files
	}
	for _, fh := range r.MultipartForm.File["file"] {
		f, err := fh.Open()
		if err != nil {
			fail(w, err)
			return nil, in, false
		}
		data, err := io.ReadAll(io.LimitReader(f, fh.Size+1))
		f.Close()
		if err != nil {
			fail(w, err)
			return nil, in, false
		}
		if int64(len(data)) != fh.Size {
			bad(w, "The attachment size changed.")
			return nil, in, false
		}
		ctype := fh.Header.Get("Content-Type")
		if _, _, err := mime.ParseMediaType(ctype); err != nil {
			ctype = "application/octet-stream"
		}
		o.Files = append(o.Files, webmail.File{Name: oneLine(fh.Filename, 200), Type: ctype, Data: data})
	}
	return o, in, true
}

func (s *Server) tooBig() string {
	return fmt.Sprintf("The message and its attachments exceed the %d MB limit", s.maxMessage()>>20)
}

func (s *Server) handleMailSend(w http.ResponseWriter, r *http.Request) {
	o, in, ok := s.readCompose(w, r, true)
	if !ok {
		return
	}
	sess := box(r)
	raw, err := o.Build(false)
	if err != nil {
		fail(w, err)
		return
	}
	// Attachments grow by a third once encoded; the mail server has the last word.
	if int64(len(raw)) > s.maxMessage()*3/2 {
		writeErr(w, http.StatusRequestEntityTooLarge, s.tooBig())
		return
	}
	if err := s.Sender.Send(sess.email, sess.acct.Password(), sess.email, o.Recipients(), raw); err != nil {
		var rej webmail.Rejected
		if !errors.As(err, &rej) {
			log.Printf("send mail from %s: %v", sess.email, err)
			writeErr(w, http.StatusBadGateway, "Could not send the message because the mail server was unreachable")
			return
		}
		s.mailFail(w, r, err)
		return
	}

	// The message is out. What follows is housekeeping: a failure is told, not fatal.
	warning := ""
	if own, err := o.Build(true); err != nil {
		warning = "The message was sent, but a copy could not be saved to Sent."
	} else if _, _, err := sess.acct.Save(webmail.RoleSent, own, imap.FlagSeen); err != nil {
		log.Printf("save sent message for %s: %v", sess.email, err)
		warning = "The message was sent, but a copy could not be saved to Sent."
	}
	if in.Answered != nil {
		sess.acct.SetFlags(in.Answered.Folder, []uint32{in.Answered.UID}, "answered", true)
	}
	if in.Draft != nil {
		sess.acct.Remove(in.Draft.Folder, []uint32{in.Draft.UID})
	}
	s.remember(r, sess.email, o)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "warning": warning})
}

// remember adds the people just written to to the address book, up to a limit.
func (s *Server) remember(r *http.Request, owner string, o *webmail.Outgoing) {
	have, err := s.Store.ListContacts(r.Context(), owner)
	if err != nil || len(have) >= maxContacts {
		return
	}
	for _, list := range [][]webmail.Addr{o.To, o.Cc, o.Bcc} {
		for _, x := range list {
			email := strings.ToLower(x.Email)
			if email == owner {
				continue
			}
			s.Store.CreateContact(r.Context(), owner, clip(x.Name, 100), email) // ErrExists is the usual answer
		}
	}
}

func (s *Server) handleMailDraft(w http.ResponseWriter, r *http.Request) {
	o, in, ok := s.readCompose(w, r, false)
	if !ok {
		return
	}
	sess := box(r)
	if in.Answered != nil {
		o.Answers = &webmail.Ref{Folder: oneLine(in.Answered.Folder, 200), UID: in.Answered.UID}
	}
	raw, err := o.Build(true)
	if err != nil {
		fail(w, err)
		return
	}
	folder, uid, err := sess.acct.Save(webmail.RoleDrafts, raw, imap.FlagDraft, imap.FlagSeen)
	if err != nil {
		s.mailFail(w, r, err)
		return
	}
	if in.Draft != nil {
		sess.acct.Remove(in.Draft.Folder, []uint32{in.Draft.UID})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "draft": msgRef{folder, uid}})
}

// A recovery code contains its expiration followed by random bytes. The stored
// digest covers both fields; redemption compares and clears it in one update.
func (s *Server) handleRecover(w http.ResponseWriter, r *http.Request) {
	var in struct{ Email, Code, Password string }
	if !readJSON(w, r, &in) {
		return
	}
	if s.Demo {
		bad(w, "Mailbox recovery is unavailable in demo mode.")
		return
	}
	ip := clientIP(r)
	if s.limiter.blocked(ip) {
		writeErr(w, 429, "Try again in 15 minutes.")
		return
	}
	refuse := func() { s.limiter.fail(ip); writeErr(w, 400, "The recovery code is invalid or expired.") }
	email := strings.ToLower(strings.TrimSpace(in.Email))
	code := strings.TrimSpace(in.Code)
	until, _, ok := strings.Cut(code, ".")
	expires, err := strconv.ParseInt(until, 10, 64)
	if !ok || err != nil || time.Now().Unix() >= expires {
		refuse()
		return
	}
	if !checkPassword(w, in.Password) {
		return
	}
	digest := auth.HashToken(code)
	id, err := s.Store.RecoveryMailbox(r.Context(), email, digest)
	if errors.Is(err, store.ErrNotFound) {
		refuse()
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	hash, err := auth.HashMailPassword(in.Password)
	if err != nil {
		fail(w, err)
		return
	}
	err = s.Store.RedeemRecovery(r.Context(), id, digest, hash)
	if errors.Is(err, store.ErrNotFound) {
		refuse()
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.mail.drop(email, "")
	s.limiter.reset(ip)
	s.auditAs(r, email, "mailbox.password", email, "Used a recovery code")
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// ---- settings and address book ----

const maxContacts = 2000

func (s *Server) handleMailPrefs(w http.ResponseWriter, r *http.Request) {
	prefs, err := s.Store.MailPrefs(r.Context(), box(r).email)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"prefs": prefs})
}

func (s *Server) handleMailPrefsSave(w http.ResponseWriter, r *http.Request) {
	var in store.MailPrefs
	if !readJSON(w, r, &in) {
		return
	}
	in.Name = oneLine(in.Name, 100)
	in.Signature = strings.TrimSpace(strings.ReplaceAll(in.Signature, "\r\n", "\n"))
	if len([]rune(in.Signature)) > 2000 {
		bad(w, "The signature can be up to 2,000 characters long")
		return
	}
	if err := s.Store.SetMailPrefs(r.Context(), box(r).email, in); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"prefs": in})
}

func (s *Server) handleMailContacts(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListContacts(r.Context(), box(r).email)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"contacts": list})
}

// readContact answers 400 and returns false when the entry cannot be saved.
func readContact(w http.ResponseWriter, r *http.Request) (store.Contact, bool) {
	var in store.Contact
	if !readJSON(w, r, &in) {
		return in, false
	}
	list, err := webmail.ParseAddrs(in.Email)
	if err != nil || len(list) != 1 || len(list[0].Email) > 255 {
		bad(w, "Invalid email address")
		return in, false
	}
	in.Name, in.Email = oneLine(in.Name, 100), strings.ToLower(list[0].Email)
	return in, true
}

func (s *Server) handleMailContactCreate(w http.ResponseWriter, r *http.Request) {
	in, ok := readContact(w, r)
	if !ok {
		return
	}
	owner := box(r).email
	if have, err := s.Store.ListContacts(r.Context(), owner); err != nil {
		fail(w, err)
		return
	} else if len(have) >= maxContacts {
		bad(w, fmt.Sprintf("The address book is full (%d contacts)", maxContacts))
		return
	}
	id, err := s.Store.CreateContact(r.Context(), owner, in.Name, in.Email)
	if errors.Is(err, store.ErrExists) {
		writeErr(w, http.StatusConflict, in.Email+" is already in your contacts")
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

func (s *Server) handleMailContactUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	in, ok := readContact(w, r)
	if !ok {
		return
	}
	in.ID = id
	err := s.Store.UpdateContact(r.Context(), box(r).email, in)
	if errors.Is(err, store.ErrExists) {
		writeErr(w, http.StatusConflict, in.Email+" is already in your contacts")
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleMailContactDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteContact(r.Context(), box(r).email, id); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// The owner changes the mailbox password: the same row an admin would reset.
func (s *Server) handleMailPassword(w http.ResponseWriter, r *http.Request) {
	var in struct{ Current, Password string }
	if !readJSON(w, r, &in) {
		return
	}
	sess := box(r)
	if s.Demo {
		bad(w, "Password changes are unavailable in demo mode")
		return
	}
	if subtle.ConstantTimeCompare([]byte(in.Current), []byte(sess.acct.Password())) != 1 {
		bad(w, "Incorrect current password")
		return
	}
	if !checkPassword(w, in.Password) {
		return
	}
	b, err := s.Store.MailboxByEmail(r.Context(), sess.email)
	if err != nil {
		fail(w, err)
		return
	}
	hash, err := auth.HashMailPassword(in.Password)
	if err != nil {
		fail(w, err)
		return
	}
	if err := s.Store.SetMailboxPassword(r.Context(), b.ID, hash); err != nil {
		fail(w, err)
		return
	}
	sess.acct.SetPassword(in.Password)
	// Sign out everywhere else, keep this browser in.
	if c, err := r.Cookie(cookieName); err == nil {
		s.mail.drop(sess.email, auth.HashToken(c.Value))
	}
	s.auditAs(r, sess.email, "mailbox.password", sess.email, "Changed by the mailbox owner")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
