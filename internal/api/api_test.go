package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/luzyver/lzvr-avion/internal/auth"
	"github.com/luzyver/lzvr-avion/internal/checks"
	"github.com/luzyver/lzvr-avion/internal/store"
	"github.com/luzyver/lzvr-avion/internal/system"
)

const testPassword = "test-passphrase"

type client struct {
	t      *testing.T
	h      http.Handler
	cookie *http.Cookie
	st     *store.Memory
	mail   *system.Demo
}

func newClient(t *testing.T) *client {
	t.Helper()
	st := store.NewMemory()
	hash, err := auth.HashPassword(testPassword)
	if err != nil {
		t.Fatal(err)
	}
	st.CreateAdmin(context.Background(), "admin", hash)
	mail := &system.Demo{Sizes: map[string]int64{}}
	srv := &Server{Store: st, Mail: mail, Checks: checks.Static{{Key: "mx", Label: "MX", State: checks.OK, Text: "Matches"}}}
	return &client{t: t, h: srv.Handler(), st: st, mail: mail}
}

// do sends a request and decodes the JSON answer.
func (c *client) do(method, path string, body any) (int, map[string]any) {
	c.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("X-Avion", "1")
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == cookieName {
			c.cookie = ck
		}
	}
	var out map[string]any
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// want fails the test unless the request answers with the given status.
func (c *client) want(status int, method, path string, body any) map[string]any {
	c.t.Helper()
	got, out := c.do(method, path, body)
	if got != status {
		c.t.Fatalf("%s %s: status %d, want %d (%v)", method, path, got, status, out)
	}
	return out
}

func (c *client) login() {
	c.t.Helper()
	c.want(200, "POST", "/api/login", map[string]string{"username": "admin", "password": testPassword})
}

type m = map[string]any

func TestLoginAndGuard(t *testing.T) {
	c := newClient(t)
	c.want(401, "GET", "/api/mailboxes", nil)
	c.want(401, "POST", "/api/login", m{"username": "admin", "password": "wrong-password"})
	c.want(401, "POST", "/api/login", m{"username": "missing", "password": testPassword})
	c.login()
	if !c.cookie.HttpOnly || c.cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie flags: %+v", c.cookie)
	}
	if out := c.want(200, "GET", "/api/session", nil); out["user"].(map[string]any)["username"] != "admin" {
		t.Fatalf("session = %v", out)
	}

	// A write without the header is refused even with a valid session.
	req := httptest.NewRequest("POST", "/api/domains", strings.NewReader(`{"name":"x.id"}`))
	req.AddCookie(c.cookie)
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("write without X-Avion: %d", rec.Code)
	}

	c.want(200, "POST", "/api/logout", nil)
	c.want(401, "GET", "/api/mailboxes", nil)
}

func TestLoginLimiter(t *testing.T) {
	c := newClient(t)
	for range loginFailures {
		c.want(401, "POST", "/api/login", m{"username": "admin", "password": "wrong-password"})
	}
	// Now even the right password waits.
	c.want(429, "POST", "/api/login", m{"username": "admin", "password": testPassword})
}

func TestMailboxLifecycle(t *testing.T) {
	c := newClient(t)
	c.login()

	c.want(400, "POST", "/api/mailboxes", m{"email": "a@example.com", "password": testPassword}) // domain not managed
	c.want(400, "POST", "/api/domains", m{"name": "invalid domain"})
	c.want(201, "POST", "/api/domains", m{"name": " Example.COM "})
	c.want(409, "POST", "/api/domains", m{"name": "example.com"})

	c.want(400, "POST", "/api/mailboxes", m{"email": "../a@example.com", "password": testPassword})
	out := c.want(201, "POST", "/api/mailboxes", m{"email": "Hello@example.com", "password": testPassword})
	id := int64(out["id"].(float64))
	c.want(409, "POST", "/api/mailboxes", m{"email": "hello@example.com", "password": testPassword})

	hash := c.st.MailboxHash(id)
	if !strings.HasPrefix(hash, auth.DovecotPrefix) {
		t.Fatalf("mailbox hash lacks the Dovecot prefix: %s", hash)
	}
	if ok, _ := auth.VerifyPassword(hash, testPassword); ok {
		t.Fatal("admin selected the initial password")
	}
}

func TestMailboxPasswordActiveDelete(t *testing.T) {
	c := newClient(t)
	c.login()
	ctx := context.Background()
	c.want(201, "POST", "/api/domains", m{"name": "example.com"})
	out := c.want(201, "POST", "/api/mailboxes", m{"email": "hello@example.com", "password": testPassword})
	id := int64(out["id"].(float64))
	path := "/api/mailboxes/" + jsonInt(id)

	c.want(404, "PUT", "/api/mailboxes/99999/password", m{"password": "new-password-1"})
	c.want(404, "PUT", path+"/password", m{"password": "new-password-1"})
	oldHash := c.st.MailboxHash(id)
	c.want(202, "POST", path+"/recovery", nil)
	if c.st.MailboxHash(id) != oldHash {
		t.Fatal("recovery request changed password")
	}

	c.want(400, "PUT", path+"/active", m{})
	c.want(200, "PUT", path+"/active", m{"active": false})
	if b, _ := c.st.MailboxByID(ctx, id); b.Active {
		t.Fatal("mailbox still active")
	}

	// Aliases: one to this mailbox, one elsewhere.
	unmanaged := c.want(400, "POST", "/api/aliases", m{"source": "x@example.net", "destination": "hello@example.com"})
	if msg, _ := unmanaged["error"].(string); !strings.HasSuffix(msg, "before creating an alias") {
		t.Fatalf("unmanaged alias domain error = %q", msg)
	}
	c.want(400, "POST", "/api/aliases", m{"source": "hello@example.com", "destination": "hello@example.com"})
	c.want(201, "POST", "/api/aliases", m{"source": "info@example.com", "destination": "hello@example.com"})
	c.want(409, "POST", "/api/aliases", m{"source": "info@example.com", "destination": "hello@example.com"})
	c.want(201, "POST", "/api/aliases", m{"source": "info@example.com", "destination": "recipient@example.com"})

	// Sign-ins belong in the audit log, not in the mailbox change history.
	for _, action := range []string{"login", "login.failed"} {
		if err := c.st.AddAudit(ctx, store.AuditEntry{Actor: "hello@example.com", Action: action, Target: "hello@example.com"}); err != nil {
			t.Fatal(err)
		}
	}
	detail := c.want(200, "GET", path, nil)
	if n := len(detail["aliases"].([]any)); n != 1 {
		t.Fatalf("aliases to the mailbox = %d, want 1", n)
	}
	if n := len(detail["history"].([]any)); n != 3 { // created, password changed, disabled
		t.Fatalf("history entries = %d, want 3", n)
	}

	// The domain is not empty: refuse.
	domains, _ := c.st.ListDomains(ctx)
	c.want(409, "DELETE", "/api/domains/"+jsonInt(domains[0].ID), nil)

	c.mail.Sizes["hello@example.com"] = 42
	c.want(200, "DELETE", path+"?purge=1", nil)
	if _, ok := c.mail.Sizes["hello@example.com"]; ok {
		t.Fatal("mail was not purged")
	}
	if left, _ := c.st.ListAliases(ctx); len(left) != 1 || left[0].Destination != "recipient@example.com" {
		t.Fatalf("aliases after delete = %+v", left)
	}
	c.want(404, "GET", path, nil)

	left, _ := c.st.ListAliases(ctx)
	c.want(200, "DELETE", "/api/aliases/"+jsonInt(left[0].ID), nil)
	if err := c.st.AddAudit(ctx, store.AuditEntry{Action: "domain.buat", Target: "example.com"}); err != nil {
		t.Fatal(err)
	}
	c.want(200, "DELETE", "/api/domains/"+jsonInt(domains[0].ID), nil)

	audit := c.want(200, "GET", "/api/audit", nil)["entries"].([]any)
	first := audit[0].(map[string]any)
	if first["action"] != "domain.delete" || first["actor"] != "admin" {
		t.Fatalf("newest audit entry = %v", first)
	}
	if historical := audit[1].(map[string]any); historical["action"] != "domain.buat" {
		t.Fatalf("historical audit entry = %v", historical)
	}
}

func TestDeleteKeepsMailWithoutPurge(t *testing.T) {
	c := newClient(t)
	c.login()
	c.want(201, "POST", "/api/domains", m{"name": "example.com"})
	out := c.want(201, "POST", "/api/mailboxes", m{"email": "hello@example.com", "password": testPassword})
	c.mail.Sizes["hello@example.com"] = 42
	c.want(200, "DELETE", "/api/mailboxes/"+jsonInt(int64(out["id"].(float64))), nil)
	if _, ok := c.mail.Sizes["hello@example.com"]; !ok {
		t.Fatal("mail was purged without being asked")
	}
	c.want(409, "POST", "/api/mailboxes", m{"email": "hello@example.com", "password": testPassword})
}

func TestAdmins(t *testing.T) {
	c := newClient(t)
	c.login()
	ctx := context.Background()
	self, _ := c.st.AdminByName(ctx, "admin")

	c.want(400, "POST", "/api/admins", m{"username": "Invalid Name!", "password": testPassword})
	c.want(409, "POST", "/api/admins", m{"username": "admin", "password": testPassword})
	out := c.want(201, "POST", "/api/admins", m{"username": "colleague", "password": testPassword})
	other := int64(out["id"].(float64))

	list := c.want(200, "GET", "/api/admins", nil)["admins"].([]any)
	if len(list) != 2 {
		t.Fatalf("admins = %d", len(list))
	}
	if _, leaked := list[0].(map[string]any)["PasswordHash"]; leaked {
		t.Fatal("password hash in the response")
	}

	c.want(400, "DELETE", "/api/admins/"+jsonInt(self.ID), nil)
	c.want(400, "PUT", "/api/admins/"+jsonInt(self.ID)+"/password", m{"password": "new-password-1"})

	// The other admin signs in, then gets a reset: their session must end.
	o := &client{t: t, h: c.h, st: c.st}
	o.want(200, "POST", "/api/login", m{"username": "colleague", "password": testPassword})
	c.want(200, "PUT", "/api/admins/"+jsonInt(other)+"/password", m{"password": "new-password-1"})
	o.want(401, "GET", "/api/admins", nil)

	c.want(400, "PUT", "/api/account/password", m{"current": "wrong-password", "password": "new-password-2"})
	c.want(200, "PUT", "/api/account/password", m{"current": testPassword, "password": "new-password-2"})
	c.want(200, "GET", "/api/admins", nil) // this browser stays in

	c.want(200, "DELETE", "/api/admins/"+jsonInt(other), nil)
	c.want(404, "DELETE", "/api/admins/"+jsonInt(other), nil)
}

func TestStatus(t *testing.T) {
	c := newClient(t)
	c.login()
	out := c.want(200, "GET", "/api/status", nil)
	if len(out["checks"].([]any)) != 1 {
		t.Fatalf("status = %v", out)
	}
}

func TestClientIP(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "203.0.113.9:1234"
	r.Header.Set("X-Forwarded-For", "1.2.3.4")
	if got := clientIP(r); got != "203.0.113.9" {
		t.Fatalf("public peer may not set the client address: %s", got)
	}
	r.RemoteAddr = "10.9.0.1:1234"
	r.Header.Set("X-Forwarded-For", "6.6.6.6, 1.2.3.4")
	if got := clientIP(r); got != "1.2.3.4" {
		t.Fatalf("proxy peer: %s", got)
	}
}

func jsonInt(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// Password limits count characters, not bytes, and the message names the real minimum.
func TestPasswordLengthCountsCharacters(t *testing.T) {
	c := newClient(t)
	c.login()
	out := c.want(201, "POST", "/api/admins", m{"username": "colleague", "password": testPassword})
	path := "/api/admins/" + jsonInt(int64(out["id"].(float64))) + "/password"

	short := strings.Repeat("é", auth.MinPasswordLen-1) // enough bytes, too few characters
	res := c.want(400, "PUT", path, m{"password": short})
	if want := "Password must be at least " + strconv.Itoa(auth.MinPasswordLen) + " characters long"; res["error"] != want {
		t.Fatalf("error = %q, want %q", res["error"], want)
	}
	c.want(200, "PUT", path, m{"password": strings.Repeat("é", auth.MinPasswordLen)})
	c.want(200, "PUT", path, m{"password": strings.Repeat("é", auth.MaxPasswordLen)}) // 512 bytes
	c.want(400, "PUT", path, m{"password": strings.Repeat("a", auth.MaxPasswordLen+1)})
}
