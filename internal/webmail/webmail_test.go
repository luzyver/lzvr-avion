package webmail

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
)

const (
	testUser = "rani@example.com"
	testPass = "test-passphrase"
)

func testAccount(t *testing.T) (*MemServer, *Account) {
	t.Helper()
	srv, err := StartMemServer()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	if err := srv.AddUser(testUser, testPass); err != nil {
		t.Fatal(err)
	}
	a, err := Login(srv.Config(), testUser, testPass)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	return srv, a
}

func build(t *testing.T, o Outgoing) []byte {
	t.Helper()
	raw, err := o.Build(false)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestLoginRefused(t *testing.T) {
	srv, _ := testAccount(t)
	if _, err := Login(srv.Config(), testUser, "wrong"); !errors.Is(err, ErrAuth) {
		t.Fatalf("err = %v, want ErrAuth", err)
	}
}

func TestFolders(t *testing.T) {
	_, a := testAccount(t)
	list, err := a.Folders()
	if err != nil {
		t.Fatal(err)
	}
	var roles []string
	for _, f := range list {
		roles = append(roles, f.Role)
	}
	if got := strings.Join(roles, ","); got != "inbox,drafts,sent,junk,trash" {
		t.Fatalf("roles = %s", got)
	}

	if err := a.CreateFolder("Projects"); err != nil {
		t.Fatal(err)
	}
	var inv Invalid
	if err := a.CreateFolder("a/b"); !errors.As(err, &inv) {
		t.Fatalf("slash: %v", err)
	}
	if err := a.CreateFolder("Sent"); !errors.As(err, &inv) {
		t.Fatalf("reserved: %v", err)
	}
	if err := a.RenameFolder("Projects", "Clients"); err != nil {
		t.Fatal(err)
	}
	if err := a.DeleteFolder("Trash"); !errors.As(err, &inv) {
		t.Fatalf("delete trash: %v", err)
	}
	if err := a.DeleteFolder("Clients"); err != nil {
		t.Fatal(err)
	}
	if err := a.DeleteFolder("Clients"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
}

func TestReadAndOrganise(t *testing.T) {
	srv, a := testAccount(t)
	from := Addr{Name: "Bima Sakti", Email: "bima@example.com"}
	to := []Addr{{Email: testUser}}
	for i, subject := range []string{"First", "Second", "Third"} {
		o := Outgoing{From: from, To: to, Subject: subject, Text: "body " + subject}
		if i == 2 {
			o.HTML = `<p onclick="x()">Hi <b>Rani</b><script>alert(1)</script><img src="https://tracker.example.com/p.gif"><img src="cid:logo@x"></p>`
			o.Files = []File{{Name: "report çé.txt", Type: "text/plain", Data: []byte("attached")}}
		}
		if !srv.Put(testUser, "INBOX", build(t, o), time.Now()) {
			t.Fatal("put")
		}
	}

	page, err := a.List("INBOX", 1, 2, "")
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 3 || len(page.Messages) != 2 || page.Messages[0].Subject != "Third" || page.Messages[1].Subject != "Second" {
		t.Fatalf("page 1 = %+v", page)
	}
	if !page.Messages[0].HasAttachment || page.Messages[1].HasAttachment || page.Messages[0].Seen {
		t.Fatalf("flags = %+v", page.Messages[0])
	}
	if got := page.Messages[0].From; len(got) != 1 || got[0] != from {
		t.Fatalf("from = %+v", got)
	}
	page, _ = a.List("INBOX", 2, 2, "")
	if len(page.Messages) != 1 || page.Messages[0].Subject != "First" {
		t.Fatalf("page 2 = %+v", page)
	}
	page, err = a.List("INBOX", 1, 20, "Second")
	if err != nil || page.Total != 1 || page.Messages[0].Subject != "Second" {
		t.Fatalf("search = %+v, %v", page, err)
	}
	if _, err := a.List("Missing folder", 1, 20, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing folder: %v", err)
	}

	uid := func(subject string) uint32 {
		p, _ := a.List("INBOX", 1, 20, "")
		for _, m := range p.Messages {
			if m.Subject == subject {
				return m.UID
			}
		}
		t.Fatalf("no message %q", subject)
		return 0
	}
	third := uid("Third")
	msg, err := a.Get("INBOX", third)
	if err != nil {
		t.Fatal(err)
	}
	if msg.Text != "body Third" || !msg.HasHTML || !msg.RemoteImages || !msg.Seen || msg.MessageID == "" {
		t.Fatalf("msg = %+v", msg)
	}
	unread, err := a.ListFiltered("INBOX", 1, 1, "", "unread")
	if err != nil || unread.Total != 2 || len(unread.Messages) != 1 || unread.Messages[0].Seen {
		t.Fatalf("paginated unread filter = %+v, %v", unread, err)
	}
	starred, err := a.ListFiltered("INBOX", 1, 20, "Third", "starred")
	if err != nil || starred.Total != 0 {
		t.Fatalf("combined starred search = %+v, %v", starred, err)
	}
	if len(msg.Attachments) != 1 || msg.Attachments[0].Name != "report çé.txt" || msg.Attachments[0].Size != 8 {
		t.Fatalf("attachments = %+v", msg.Attachments)
	}
	html, err := a.HTML("INBOX", third)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, "script") || strings.Contains(html, "onclick") || !strings.Contains(html, "<b>Rani</b>") {
		t.Fatalf("html = %s", html)
	}
	if got := EmbedCID(html, func(cid string) string { return "/p?cid=" + cid }); !strings.Contains(got, `src="/p?cid=logo@x"`) {
		t.Fatalf("cid = %s", got)
	}
	part, err := a.Part("INBOX", third, msg.Attachments[0].ID, "")
	if err != nil || string(part.Data) != "attached" {
		t.Fatalf("part = %+v, %v", part, err)
	}
	if _, err := a.Get("INBOX", 9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing uid: %v", err)
	}

	if err := a.SetFlags("INBOX", []uint32{third}, "seen", false); err != nil {
		t.Fatal(err)
	}
	if err := a.SetFlags("INBOX", []uint32{third}, "flagged", true); err != nil {
		t.Fatal(err)
	}
	page, _ = a.List("INBOX", 1, 20, "")
	if page.Messages[0].Seen || !page.Messages[0].Flagged {
		t.Fatalf("after flags = %+v", page.Messages[0])
	}
	folders, _ := a.Folders()
	if folders[0].Total != 3 || folders[0].Unseen != 3 {
		t.Fatalf("inbox = %+v", folders[0])
	}

	if err := a.Move("INBOX", []uint32{uid("First")}, "Junk"); err != nil {
		t.Fatal(err)
	}
	if err := a.Delete("INBOX", []uint32{uid("Second")}); err != nil {
		t.Fatal(err)
	}
	count := func(folder string) int {
		p, err := a.List(folder, 1, 20, "")
		if err != nil {
			t.Fatal(err)
		}
		return p.Total
	}
	if count("INBOX") != 1 || count("Junk") != 1 || count("Trash") != 1 {
		t.Fatalf("counts = %d %d %d", count("INBOX"), count("Junk"), count("Trash"))
	}
	// Deleting from the trash is for good.
	p, _ := a.List("Trash", 1, 20, "")
	if err := a.Delete("Trash", []uint32{p.Messages[0].UID}); err != nil {
		t.Fatal(err)
	}
	if count("Trash") != 0 {
		t.Fatal("trash not emptied by delete")
	}
	if err := a.Empty("Junk"); err != nil {
		t.Fatal(err)
	}
	if count("Junk") != 0 {
		t.Fatal("junk not emptied")
	}
	var inv Invalid
	if err := a.Empty("INBOX"); !errors.As(err, &inv) {
		t.Fatalf("empty inbox: %v", err)
	}
}

func TestSaveAndBcc(t *testing.T) {
	_, a := testAccount(t)
	o := Outgoing{
		From: Addr{Name: "Rani", Email: testUser}, To: []Addr{{Email: "a@example.com"}}, Bcc: []Addr{{Email: "hidden@example.com"}},
		Subject: "Test çé", Text: "hello\nsecond line", InReplyTo: "original@example.com", References: []string{"original@example.com"},
	}
	out := build(t, o)
	if strings.Contains(string(out), "hidden@example.com") {
		t.Fatal("Bcc leaked into the outgoing message")
	}
	if got := o.Recipients(); len(got) != 2 {
		t.Fatalf("recipients = %v", got)
	}
	own, err := o.Build(true)
	if err != nil {
		t.Fatal(err)
	}
	folder, uid, err := a.Save(RoleSent, own, imap.FlagSeen)
	if err != nil || folder != "Sent" || uid == 0 {
		t.Fatalf("save = %s %d %v", folder, uid, err)
	}
	msg, err := a.Get(folder, uid)
	if err != nil {
		t.Fatal(err)
	}
	if msg.Subject != "Test çé" || msg.Text != "hello\nsecond line" {
		t.Fatalf("msg = %q %q", msg.Subject, msg.Text)
	}
	if len(msg.Bcc) != 1 || msg.InReplyTo != "original@example.com" || len(msg.References) != 1 {
		t.Fatalf("headers = %+v", msg)
	}
}

func TestParseAddrs(t *testing.T) {
	got, err := ParseAddrs(`Bima <bima@example.com>; cici@example.com, `)
	if err != nil || len(got) != 2 || got[0].Name != "Bima" || got[1].Email != "cici@example.com" {
		t.Fatalf("got %+v, %v", got, err)
	}
	for _, bad := range []string{"invalid address", "a@local", "a@b.id\nBcc: x@y.id"} {
		if _, err := ParseAddrs(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if got, err := ParseAddrs("  "); err != nil || len(got) != 0 {
		t.Fatalf("empty = %v, %v", got, err)
	}
}

func TestReconnect(t *testing.T) {
	_, a := testAccount(t)
	a.mu.Lock()
	a.c.Close()
	a.mu.Unlock()
	if _, err := a.Folders(); err != nil {
		t.Fatalf("after drop: %v", err)
	}
}

func TestLegacyIMAPRefusesSelectiveRemoval(t *testing.T) {
	srv, err := startMemServer(imap.CapSet{imap.CapIMAP4rev1: {}})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	if err := srv.AddUser(testUser, testPass); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		srv.Put(testUser, "INBOX", []byte("Subject: Old\r\n\r\nbody"), time.Now())
	}
	a, err := Login(srv.Config(), testUser, testPass)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	for _, err := range []error{a.Remove("INBOX", []uint32{1}), a.Move("INBOX", []uint32{1}, "Trash")} {
		var invalid Invalid
		if !errors.As(err, &invalid) {
			t.Fatalf("unexpected result: %v", err)
		}
	}
	list, err := a.List("INBOX", 1, 50, "")
	if err != nil || list.Total != 2 {
		t.Fatalf("inbox changed: %+v %v", list, err)
	}
}
func TestForwardAttachmentBudget(t *testing.T) {
	srv, a := testAccount(t)
	msg := Outgoing{From: Addr{Email: testUser}, To: []Addr{{Email: testUser}}, Text: "body", Files: []File{{Name: "a.txt", Type: "text/plain", Data: []byte("abc")}, {Name: "b.txt", Type: "text/plain", Data: []byte("12345")}}}
	srv.Put(testUser, "INBOX", build(t, msg), time.Now())
	files, err := a.Files("INBOX", 1, []int{2}, 5)
	if err != nil || len(files) != 1 || string(files[0].Data) != "12345" {
		t.Fatalf("selected files: %+v %v", files, err)
	}
	if _, err := a.Files("INBOX", 1, []int{2, 1}, 7); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("combined quota: %v", err)
	}
}

func TestParseAddrsNamesTheBadOne(t *testing.T) {
	_, err := ParseAddrs(`bima@example.com, not an address, "Doe, J" <j@example.com>`)
	if err == nil || !strings.Contains(err.Error(), `"not an address" is not a valid email address`) {
		t.Fatalf("err = %v", err)
	}
	_, err = ParseAddrs("a@local")
	if err == nil || !strings.Contains(err.Error(), `"a@local" is not a complete email address`) {
		t.Fatalf("err = %v", err)
	}
}

func TestDraftKeepsWhatItAnswers(t *testing.T) {
	o := Outgoing{From: Addr{Email: testUser}, Subject: "Re: x", Text: "hi", Answers: &Ref{Folder: "Projek ñ", UID: 42}}
	raw, err := o.Build(true)
	if err != nil {
		t.Fatal(err)
	}
	got := parse(raw).msg.Answers
	if got == nil || got.Folder != "Projek ñ" || got.UID != 42 {
		t.Fatalf("answers = %+v", got)
	}
	o.Answers = nil
	o.id = ""
	raw, _ = o.Build(true)
	if parse(raw).msg.Answers != nil {
		t.Fatal("answers written without a reference")
	}
}
