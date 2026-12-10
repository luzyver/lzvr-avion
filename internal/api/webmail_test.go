package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luzyver/lzvr-avion/internal/auth"
	"github.com/luzyver/lzvr-avion/internal/store"
	"github.com/luzyver/lzvr-avion/internal/webmail"
)

const (
	rani = "rani@example.com"
	bima = "bima@example.com"
)

// mailClient is a server with two mailboxes on an in-memory mail server.
func mailClient(t *testing.T) (*client, *Server, *webmail.MemServer) {
	t.Helper()
	c := newClient(t)
	mem, err := webmail.StartMemServer()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mem.Close)
	ctx := context.Background()
	domain, _ := c.st.CreateDomain(ctx, "example.com")
	hash, _ := auth.HashMailPassword(testPassword)
	for _, email := range []string{rani, bima} {
		c.st.CreateMailbox(ctx, domain, email, hash)
		if err := mem.AddUser(email, testPassword); err != nil {
			t.Fatal(err)
		}
	}
	cfg := mem.Config()
	srv := &Server{Store: c.st, Mail: c.mail, IMAP: &cfg, Sender: mem}
	c.h = srv.Handler()
	return c, srv, mem
}

func (c *client) loginAs(email string) {
	c.t.Helper()
	c.want(200, "POST", "/api/login", m{"username": email, "password": testPassword})
}

// get fetches a path that does not answer JSON.
func (c *client) get(path string) *httptest.ResponseRecorder {
	c.t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	req.AddCookie(c.cookie)
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	return rec
}

// form posts a compose request: the JSON beside the files.
func (c *client) form(status int, path string, data m, files map[string]string) m {
	c.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	raw, _ := json.Marshal(data)
	mw.WriteField("data", string(raw))
	for name, body := range files {
		w, _ := mw.CreateFormFile("file", name)
		w.Write([]byte(body))
	}
	mw.Close()
	req := httptest.NewRequest("POST", path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Avion", "1")
	req.AddCookie(c.cookie)
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	var out m
	json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != status {
		t := c.t
		t.Fatalf("POST %s: status %d, want %d (%v)", path, rec.Code, status, out)
	}
	return out
}

func (c *client) messages(folder string) []any {
	c.t.Helper()
	out := c.want(200, "GET", "/api/mail/messages?folder="+url.QueryEscape(folder), nil)
	return out["messages"].([]any)
}

func ref(folder string, msg any) string {
	return "folder=" + url.QueryEscape(folder) + "&uid=" + jsonInt(int64(msg.(m)["uid"].(float64)))
}

func TestMailboxLogin(t *testing.T) {
	c, _, _ := mailClient(t)
	c.want(401, "POST", "/api/login", m{"username": rani, "password": "wrong-password"})
	c.want(401, "POST", "/api/login", m{"username": "missing@example.com", "password": testPassword})
	c.want(401, "GET", "/api/mail/folders", nil)
	c.loginAs(rani)
	out := c.want(200, "GET", "/api/session", nil)
	if out["user"] != nil || out["mailbox"].(m)["email"] != rani {
		t.Fatalf("session = %v", out)
	}
	// A mailbox owner is not an admin, and an admin has no mailbox.
	c.want(401, "GET", "/api/mailboxes", nil)
	c.want(401, "GET", "/api/audit", nil)
	c.want(200, "GET", "/api/mail/folders", nil)
	c.want(200, "POST", "/api/logout", nil)
	c.want(401, "GET", "/api/mail/folders", nil)

	c.login()
	c.want(401, "GET", "/api/mail/folders", nil)
	if out := c.want(200, "GET", "/api/audit", nil); !strings.Contains(jsonText(out), `"login.failed"`) || !strings.Contains(jsonText(out), rani) {
		t.Fatalf("audit lacks the mailbox logins: %v", out)
	}
}

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestWebmailOff(t *testing.T) {
	c, srv, _ := mailClient(t)
	srv.IMAP = nil
	c.want(401, "POST", "/api/login", m{"username": rani, "password": testPassword})
	if out := c.want(200, "GET", "/api/session", nil); out["webmail"] != false {
		t.Fatalf("session = %v", out)
	}
}

func TestInactiveMailboxCannotLogin(t *testing.T) {
	c, _, _ := mailClient(t)
	b, _ := c.st.MailboxByEmail(context.Background(), rani)
	c.st.SetMailboxActive(context.Background(), b.ID, false)
	c.want(401, "POST", "/api/login", m{"username": rani, "password": testPassword})
}

func TestSendReadReply(t *testing.T) {
	c, _, _ := mailClient(t)
	c.loginAs(rani)
	c.want(200, "PUT", "/api/mail/prefs", m{"name": "Rani Wijaya", "signature": "Best,\nRani"})
	c.form(400, "/api/mail/send", m{"to": "", "subject": "empty"}, nil)
	c.form(400, "/api/mail/send", m{"to": "invalid address", "subject": "x"}, nil)
	out := c.form(200, "/api/mail/send", m{
		"to": "Bima <" + bima + ">", "bcc": "hidden@example.com", "subject": "Report",
		"text": "", "html": `<p>Hi <b>Bima</b><script>alert(1)</script></p>`,
	}, map[string]string{"data.csv": "a,b\n1,2\n"})
	if out["warning"] != "" {
		t.Fatalf("warning = %v", out["warning"])
	}

	sent := c.messages("Sent")
	if len(sent) != 1 || sent[0].(m)["seen"] != true {
		t.Fatalf("sent = %v", sent)
	}
	own := c.want(200, "GET", "/api/mail/message?"+ref("Sent", sent[0]), nil)["message"].(m)
	if len(own["bcc"].([]any)) != 1 {
		t.Fatalf("own copy lost Bcc: %v", own)
	}
	contacts := c.want(200, "GET", "/api/mail/contacts", nil)["contacts"].([]any)
	if len(contacts) != 2 {
		t.Fatalf("contacts = %v", contacts)
	}

	// The other side.
	b := &client{t: t, h: c.h, st: c.st}
	b.loginAs(bima)
	inbox := b.messages("INBOX")
	if len(inbox) != 1 || inbox[0].(m)["seen"] != false || inbox[0].(m)["hasAttachment"] != true {
		t.Fatalf("inbox = %v", inbox)
	}
	q := ref("INBOX", inbox[0])
	msg := b.want(200, "GET", "/api/mail/message?"+q, nil)["message"].(m)
	if msg["subject"] != "Report" || msg["text"] != "Hi Bima" || msg["hasHtml"] != true {
		t.Fatalf("msg = %v", msg)
	}
	if from := msg["from"].([]any)[0].(m); from["name"] != "Rani Wijaya" || from["email"] != rani {
		t.Fatalf("from = %v", from)
	}
	if len(msg["bcc"].([]any)) != 0 {
		t.Fatal("Bcc reached the recipient")
	}

	rec := b.get("/api/mail/message/html?" + q)
	body := rec.Body.String()
	csp := rec.Header().Get("Content-Security-Policy")
	if rec.Code != 200 || strings.Contains(body, "alert") || !strings.Contains(body, "<b>Bima</b>") {
		t.Fatalf("html %d: %s", rec.Code, body)
	}
	if !strings.Contains(csp, "sandbox") || !strings.Contains(csp, "default-src 'none'") || strings.Contains(csp, "https:") {
		t.Fatalf("csp = %s", csp)
	}
	if csp := b.get("/api/mail/message/html?" + q + "&images=1").Header().Get("Content-Security-Policy"); !strings.Contains(csp, "https:") {
		t.Fatalf("csp with images = %s", csp)
	}

	att := msg["attachments"].([]any)[0].(m)
	rec = b.get("/api/mail/message/part?" + q + "&id=" + jsonInt(int64(att["id"].(float64))))
	if rec.Code != 200 || rec.Body.String() != "a,b\n1,2\n" || !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("part %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}
	if rec := b.get("/api/mail/message/raw?" + q); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Subject: Report") {
		t.Fatalf("raw %d", rec.Code)
	}

	// Reply, with the attachment taken over; the original gets the answered mark.
	uid := inbox[0].(m)["uid"]
	b.form(400, "/api/mail/draft", m{"keep": m{"folder": "INBOX", "uid": uid, "ids": []any{att["id"], att["id"]}}}, nil)
	b.form(200, "/api/mail/send", m{
		"to": rani, "subject": "Re: Report", "text": "Thank you.",
		"inReplyTo": msg["messageId"], "references": []any{msg["messageId"]},
		"answered": m{"folder": "INBOX", "uid": uid},
		"keep":     m{"folder": "INBOX", "uid": uid, "ids": []any{att["id"]}},
	}, nil)
	if got := b.messages("INBOX")[0].(m); got["answered"] != true {
		t.Fatalf("not marked answered: %v", got)
	}
	reply := c.messages("INBOX")
	if len(reply) != 1 || reply[0].(m)["hasAttachment"] != true {
		t.Fatalf("reply = %v", reply)
	}
	got := c.want(200, "GET", "/api/mail/message?"+ref("INBOX", reply[0]), nil)["message"].(m)
	if got["inReplyTo"] != msg["messageId"] {
		t.Fatalf("thread headers = %v", got)
	}
}

func TestDraftsAndOrganise(t *testing.T) {
	c, _, mem := mailClient(t)
	c.loginAs(rani)
	// A draft may be half-written.
	out := c.form(200, "/api/mail/draft", m{"to": "bim", "subject": "Work in progress", "text": "one"}, nil)
	first := out["draft"].(m)
	out = c.form(200, "/api/mail/draft", m{"to": bima, "subject": "Work in progress", "text": "two", "draft": first}, nil)
	drafts := c.messages("Drafts")
	if len(drafts) != 1 || drafts[0].(m)["uid"] != out["draft"].(m)["uid"] {
		t.Fatalf("drafts = %v", drafts)
	}
	c.form(200, "/api/mail/send", m{"to": bima, "subject": "Finished", "text": "three", "draft": out["draft"]}, nil)
	if n := len(c.messages("Drafts")); n != 0 {
		t.Fatalf("%d drafts left after sending", n)
	}

	for _, subject := range []string{"One", "Two"} {
		o := webmail.Outgoing{From: webmail.Addr{Email: bima}, To: []webmail.Addr{{Email: rani}}, Subject: subject, Text: "body"}
		raw, _ := o.Build(false)
		mem.Put(rani, "INBOX", raw, time.Now())
	}
	inbox := c.messages("INBOX")
	uids := []any{inbox[0].(m)["uid"], inbox[1].(m)["uid"]}
	c.want(400, "POST", "/api/mail/messages/flags", m{"folder": "INBOX", "uids": []any{}, "flag": "seen", "on": true})
	c.want(400, "POST", "/api/mail/messages/flags", m{"folder": "INBOX", "uids": uids, "flag": "unknown", "on": true})
	c.want(200, "POST", "/api/mail/messages/flags", m{"folder": "INBOX", "uids": uids, "flag": "flagged", "on": true})
	c.want(201, "POST", "/api/mail/folders", m{"name": "Projects"})
	c.want(400, "POST", "/api/mail/folders", m{"name": "a/b"})
	c.want(200, "POST", "/api/mail/messages/move", m{"folder": "INBOX", "uids": uids[:1], "to": "Projects"})
	c.want(200, "PUT", "/api/mail/folders", m{"name": "Projects", "to": "Clients"})
	if got := c.messages("Clients"); len(got) != 1 || got[0].(m)["flagged"] != true {
		t.Fatalf("moved = %v", got)
	}
	c.want(200, "POST", "/api/mail/messages/delete", m{"folder": "INBOX", "uids": uids[1:]})
	if len(c.messages("INBOX")) != 0 || len(c.messages("Trash")) != 1 {
		t.Fatal("delete did not move to the trash")
	}
	c.want(400, "POST", "/api/mail/folders/empty", m{"name": "INBOX"})
	c.want(200, "POST", "/api/mail/folders/empty", m{"name": "Trash"})
	if len(c.messages("Trash")) != 0 {
		t.Fatal("trash not emptied")
	}
	c.want(200, "DELETE", "/api/mail/folders?name=Clients", nil)
	c.want(404, "GET", "/api/mail/messages?folder=Clients", nil)
	c.want(404, "GET", "/api/mail/message?folder=INBOX&uid=999", nil)
}

func TestSendTooLarge(t *testing.T) {
	c, srv, _ := mailClient(t)
	srv.MaxMessage = 1 << 10
	c.loginAs(rani)
	c.form(413, "/api/mail/send", m{"to": bima, "subject": "large"}, map[string]string{"large.bin": strings.Repeat("x", 4<<10)})
}

func TestContactsAreOwnersOnly(t *testing.T) {
	c, _, _ := mailClient(t)
	c.loginAs(rani)
	id := c.want(201, "POST", "/api/mail/contacts", m{"name": "Cici", "email": "Cici@Example.com"})["id"].(float64)
	c.want(409, "POST", "/api/mail/contacts", m{"name": "Duplicate", "email": "cici@example.com"})
	c.want(400, "POST", "/api/mail/contacts", m{"name": "x", "email": "invalid"})
	path := "/api/mail/contacts/" + jsonInt(int64(id))
	c.want(200, "PUT", path, m{"name": "Cici A", "email": "cici@example.com"})

	b := &client{t: t, h: c.h, st: c.st}
	b.loginAs(bima)
	if got := b.want(200, "GET", "/api/mail/contacts", nil)["contacts"].([]any); len(got) != 0 {
		t.Fatalf("another mailbox sees the contacts: %v", got)
	}
	b.want(404, "PUT", path, m{"name": "Unauthorized edit", "email": "x@example.com"})
	b.want(404, "DELETE", path, nil)
	c.want(200, "DELETE", path, nil)
}

// An admin resetting, disabling or deleting a mailbox signs its owner out of the panel.
func TestAdminActionsEndMailSessions(t *testing.T) {
	c, _, _ := mailClient(t)
	b, _ := c.st.MailboxByEmail(context.Background(), rani)
	path := "/api/mailboxes/" + jsonInt(b.ID)
	admin := &client{t: t, h: c.h, st: c.st}
	admin.login()

	c.loginAs(rani)
	admin.want(200, "PUT", path+"/active", m{"active": false})
	c.want(401, "GET", "/api/mail/folders", nil)
	admin.want(200, "PUT", path+"/active", m{"active": true})

	c.loginAs(rani)
	admin.want(202, "POST", path+"/recovery", nil)
	c.want(200, "GET", "/api/mail/folders", nil)

	c.loginAs(rani) // the in-memory mail server still knows the old password
	c.want(201, "POST", "/api/mail/contacts", m{"name": "Cici", "email": "cici@example.com"})
	admin.want(200, "DELETE", path, nil)
	c.want(401, "GET", "/api/mail/folders", nil)
	if got, _ := c.st.ListContacts(context.Background(), rani); len(got) != 0 {
		t.Fatalf("contacts outlive the mailbox: %v", got)
	}
}

func TestOwnPassword(t *testing.T) {
	c, srv, _ := mailClient(t)
	c.loginAs(rani)
	other := &client{t: t, h: c.h, st: c.st}
	other.loginAs(rani)
	c.want(400, "PUT", "/api/mail/password", m{"current": "wrong-password", "password": "new-password-123"})
	c.want(400, "PUT", "/api/mail/password", m{"current": testPassword, "password": "short"})
	c.want(200, "PUT", "/api/mail/password", m{"current": testPassword, "password": "new-password-123"})
	b, _ := c.st.MailboxByEmail(context.Background(), rani)
	if ok, _ := auth.VerifyPassword(c.st.MailboxHash(b.ID), "new-password-123"); !ok {
		t.Fatal("the stored hash was not replaced")
	}
	if c.want(200, "GET", "/api/session", nil)["mailbox"] == nil {
		t.Fatal("this browser was signed out")
	}
	other.want(401, "GET", "/api/mail/folders", nil)

	srv.Demo = true
	c.want(400, "PUT", "/api/mail/password", m{"current": "new-password-123", "password": "another-password-123"})
}

func TestSessionLimitPerMailbox(t *testing.T) {
	c, _, _ := mailClient(t)
	c.loginAs(rani)
	for range mailPerAddress {
		(&client{t: t, h: c.h, st: c.st}).loginAs(rani)
	}
	c.want(401, "GET", "/api/mail/folders", nil)
}

func TestRecoveryCodeIsBoundToOwnerAndSingleUse(t *testing.T) {
	c, _, _ := mailClient(t)
	c.loginAs(rani)
	ctx := context.Background()
	issue := func(until time.Time) string {
		token, _, err := auth.NewToken()
		if err != nil {
			t.Fatal(err)
		}
		code := jsonInt(until.Unix()) + "." + token
		if err := c.st.IssueRecovery(ctx, rani, auth.HashToken(code)); err != nil {
			t.Fatal(err)
		}
		return code
	}
	recover := func(status int, email, code string) {
		c.want(status, "POST", "/api/recover", m{"email": email, "code": code, "password": "new-recovery-password"})
	}
	recover(400, rani, issue(time.Now().Add(-time.Minute)))
	old := issue(time.Now().Add(time.Minute))
	code := issue(time.Now().Add(time.Minute))
	recover(400, rani, old)
	recover(400, bima, code)
	recover(200, rani, code)
	recover(400, rani, code)
	c.want(401, "GET", "/api/mail/folders", nil)
	b, _ := c.st.MailboxByEmail(ctx, rani)
	if ok, _ := auth.VerifyPassword(c.st.MailboxHash(b.ID), "new-recovery-password"); !ok {
		t.Fatal("the mailbox owner's password did not change")
	}
}

// A mailbox that is also an admin signs in once, with the mailbox password, and gets
// both halves; the admin half lasts exactly as long as the mailbox session.
func TestMailboxAdmin(t *testing.T) {
	c, _, _ := mailClient(t)
	ctx := context.Background()
	admin := &client{t: t, h: c.h, st: c.st}
	admin.login()

	admin.want(400, "POST", "/api/admins", m{"username": "missing@example.com"})
	id := jsonInt(int64(admin.want(201, "POST", "/api/admins", m{"username": rani})["id"].(float64)))
	// The password is the mailbox's own: nothing to reset from here.
	admin.want(400, "PUT", "/api/admins/"+id+"/password", m{"password": "another-password-123"})

	c.loginAs(rani)
	out := c.want(200, "GET", "/api/session", nil)
	if out["user"].(m)["username"] != rani || out["mailbox"].(m)["email"] != rani {
		t.Fatalf("session = %v", out)
	}
	c.want(200, "GET", "/api/mailboxes", nil)
	c.want(200, "GET", "/api/mail/folders", nil)
	c.want(400, "PUT", "/api/account/password", m{"current": testPassword, "password": "another-password-123"})

	// Another mailbox stays a mailbox.
	other := &client{t: t, h: c.h, st: c.st}
	other.loginAs(bima)
	other.want(401, "GET", "/api/mailboxes", nil)

	// Deactivating the mailbox ends the admin half too.
	b, _ := c.st.MailboxByEmail(ctx, rani)
	path := "/api/mailboxes/" + jsonInt(b.ID)
	admin.want(200, "PUT", path+"/active", m{"active": false})
	c.want(401, "GET", "/api/mailboxes", nil)
	c.want(401, "POST", "/api/login", m{"username": rani, "password": testPassword})
	admin.want(200, "PUT", path+"/active", m{"active": true})

	c.loginAs(rani)
	c.want(200, "POST", "/api/logout", nil)
	c.want(401, "GET", "/api/mailboxes", nil)

	// Deleting the mailbox takes its admin account along, so a new owner of the
	// address does not inherit the panel.
	admin.want(200, "DELETE", path, nil)
	if _, err := c.st.AdminByName(ctx, rani); err == nil {
		t.Fatal("the admin account outlived its mailbox")
	}
}

// faultStore is a store that can fail one call or hold another one up.
type faultStore struct {
	store.Store
	deleteAdmin error
	// held is called once, with a mailbox that was just read and not yet returned.
	held func()
	done atomic.Bool
}

func (f *faultStore) DeleteAdmin(ctx context.Context, id int64) error {
	if f.deleteAdmin != nil {
		return f.deleteAdmin
	}
	return f.Store.DeleteAdmin(ctx, id)
}

func (f *faultStore) MailboxByEmail(ctx context.Context, email string) (store.Mailbox, error) {
	b, err := f.Store.MailboxByEmail(ctx, email)
	// Not sync.Once: the other callers must pass while the first one is held.
	if f.held != nil && f.done.CompareAndSwap(false, true) {
		f.held()
	}
	return b, err
}

// A mailbox whose admin account cannot be removed is not deleted either, and an admin
// account left under an address never passes to the next mailbox with that address.
func TestMailboxAdminRevoked(t *testing.T) {
	c, srv, _ := mailClient(t)
	ctx := context.Background()
	fs := &faultStore{Store: c.st, deleteAdmin: errors.New("database connection lost")}
	srv.Store = fs
	c.login()
	c.want(201, "POST", "/api/admins", m{"username": rani})
	b, _ := c.st.MailboxByEmail(ctx, rani)
	path := "/api/mailboxes/" + jsonInt(b.ID)

	c.want(500, "DELETE", path, nil)
	if _, err := c.st.MailboxByEmail(ctx, rani); err != nil {
		t.Fatal("the mailbox was deleted although its admin account could not be")
	}
	if _, err := c.st.AdminByName(ctx, rani); err != nil {
		t.Fatal("the admin account is gone although the deletion failed")
	}

	// The same for an account left behind by a mailbox removed outside the panel.
	const replacement = "new@example.com"
	c.st.CreateAdmin(ctx, replacement, "")
	c.want(500, "POST", "/api/mailboxes", m{"email": replacement})
	if _, err := c.st.MailboxByEmail(ctx, replacement); err == nil {
		t.Fatal("the address was handed out with its old admin account still there")
	}

	fs.deleteAdmin = nil
	c.want(201, "POST", "/api/mailboxes", m{"email": replacement})
	if _, err := c.st.AdminByName(ctx, replacement); err == nil {
		t.Fatal("the new mailbox inherited the old admin account")
	}
	c.want(200, "DELETE", path, nil)
	if _, err := c.st.AdminByName(ctx, rani); err == nil {
		t.Fatal("the admin account outlived its mailbox")
	}
}

// A login that the mail server already accepted, and that finishes only after the
// mailbox was deactivated, opens neither the mail nor the panel.
func TestMailboxAdminLoginRacesDeactivation(t *testing.T) {
	c, srv, _ := mailClient(t)
	ctx := context.Background()
	admin := &client{t: t, h: c.h, st: c.st}
	admin.login()
	admin.want(201, "POST", "/api/admins", m{"username": rani})
	b, _ := c.st.MailboxByEmail(ctx, rani)

	entered, release := make(chan struct{}), make(chan struct{})
	srv.Store = &faultStore{Store: c.st, held: func() { close(entered); <-release }}
	status := make(chan int)
	go func() {
		code, _ := c.do("POST", "/api/login", m{"username": rani, "password": testPassword})
		status <- code
	}()
	// The login has read the mailbox as active and is on its way to the mail server.
	<-entered
	admin.want(200, "PUT", "/api/mailboxes/"+jsonInt(b.ID)+"/active", m{"active": false})
	close(release)
	if code := <-status; code != 401 {
		t.Fatalf("login finished after the deactivation: status %d, want 401", code)
	}
	srv.mail.mu.Lock()
	left := len(srv.mail.m)
	srv.mail.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d mailbox session(s) survived the deactivation", left)
	}
}

// A session that outlives the deactivation all the same is refused by the panel.
func TestMailboxAdminNeedsActiveMailbox(t *testing.T) {
	c, _, _ := mailClient(t)
	ctx := context.Background()
	c.st.CreateAdmin(ctx, rani, "")
	c.loginAs(rani)
	c.want(200, "GET", "/api/mailboxes", nil)
	b, _ := c.st.MailboxByEmail(ctx, rani)
	// Straight in the store: no handler drops the session.
	c.st.SetMailboxActive(ctx, b.ID, false)
	c.want(401, "GET", "/api/mailboxes", nil)
	if out := c.want(200, "GET", "/api/session", nil); out["user"] != nil {
		t.Fatalf("session = %v", out)
	}
}

// A login the mail server accepted for the old owner, finishing after the address was
// deleted, created again and made an admin, does not get the new owner's panel.
func TestMailboxAdminLoginRacesReuse(t *testing.T) {
	c, srv, _ := mailClient(t)
	ctx := context.Background()
	admin := &client{t: t, h: c.h, st: c.st}
	admin.login()
	old, _ := c.st.MailboxByEmail(ctx, rani)

	entered, release := make(chan struct{}), make(chan struct{})
	srv.Store = &faultStore{Store: c.st, held: func() { close(entered); <-release }}
	status := make(chan int)
	go func() {
		code, _ := c.do("POST", "/api/login", m{"username": rani, "password": testPassword})
		status <- code
	}()
	<-entered
	admin.want(200, "DELETE", "/api/mailboxes/"+jsonInt(old.ID), nil)
	admin.want(201, "POST", "/api/mailboxes", m{"email": rani})
	admin.want(201, "POST", "/api/admins", m{"username": rani})
	if now, err := c.st.MailboxByEmail(ctx, rani); err != nil || now.ID == old.ID {
		t.Fatalf("the address was not created anew: %+v, %v", now, err)
	}
	close(release)
	if code := <-status; code != 401 {
		t.Fatalf("the old owner's login finished on the new mailbox: status %d, want 401", code)
	}
	srv.mail.mu.Lock()
	left := len(srv.mail.m)
	srv.mail.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d mailbox session(s) of the old owner survived", left)
	}
}
