package main

import (
	"context"
	"fmt"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/luzyver/lzvr-avion/internal/auth"
	"github.com/luzyver/lzvr-avion/internal/checks"
	"github.com/luzyver/lzvr-avion/internal/store"
	"github.com/luzyver/lzvr-avion/internal/system"
	"github.com/luzyver/lzvr-avion/internal/webmail"
)

// The demo sign-in. It only exists in -demo mode, where nothing real is behind it.
const (
	demoUser     = "admin"
	demoPassword = "avion-demo-123"
	demoMailbox  = "admin@example.com" // the mailbox whose inbox is filled
)

// demoBoxes are the mailboxes of the made-up server; off marks the disabled one.
var demoBoxes = []struct {
	name string
	size int64
	off  bool
}{
	{"admin", 384 << 20, false}, {"hello", 121 << 20, false}, {"billing", 912 << 20, false},
	{"noreply", 28 << 20, false}, {"dev", 216 << 20, false}, {"former", 92 << 20, true},
}

// demoData builds the made-up server the -demo mode shows.
func demoData() (store.Store, system.Mail, checks.Checker, error) {
	ctx := context.Background()
	st := store.NewMemory()
	hash, err := auth.HashPassword(demoPassword)
	if err != nil {
		return nil, nil, nil, err
	}
	st.CreateAdmin(ctx, demoUser, hash)
	st.CreateAdmin(ctx, "operator", hash)

	domain, _ := st.CreateDomain(ctx, "example.com")
	sizes := map[string]int64{}
	for _, b := range demoBoxes {
		email := b.name + "@example.com"
		// The webmail checks the password with the mail server, not this hash; one shared
		// hash keeps the start quick.
		id, _ := st.CreateMailbox(ctx, domain, email, auth.DovecotPrefix+hash)
		if b.off {
			st.SetMailboxActive(ctx, id, false)
		}
		sizes[email] = b.size
	}
	st.CreateAlias(ctx, domain, "postmaster@example.com", "admin@example.com")
	st.CreateAlias(ctx, domain, "abuse@example.com", "admin@example.com")
	st.CreateAlias(ctx, domain, "info@example.com", "hello@example.com")
	st.CreateAlias(ctx, domain, "info@example.com", "archive@example.com")

	now := time.Now()
	for _, e := range []store.AuditEntry{
		{At: now.Add(-26 * 24 * time.Hour), Action: "mailbox.create", Target: "admin@example.com"},
		{At: now.Add(-10 * 24 * time.Hour), Action: "alias.create", Target: "abuse@example.com", Detail: "To admin@example.com"},
		{At: now.Add(-9 * 24 * time.Hour), Action: "mailbox.disable", Target: "former@example.com"},
		{At: now.Add(-2 * 24 * time.Hour), Action: "mailbox.password", Target: "admin@example.com"},
	} {
		e.Actor, e.IP = demoUser, "10.9.0.1"
		st.AddAudit(ctx, e)
	}

	band := checks.Static{
		{Key: "postfix", Label: "Postfix", State: checks.OK, Text: "Active"},
		{Key: "dovecot", Label: "Dovecot", State: checks.OK, Text: "Active"},
		{Key: "rspamd", Label: "Rspamd", State: checks.OK, Text: "Active"},
		{Key: "cert", Label: "Certificate", State: checks.OK, Text: "63 days"},
		{Key: "queue", Label: "Queue", State: checks.OK, Text: "0 queued"},
		{Key: "mx", Label: "MX", State: checks.OK, Text: "Matches"},
		{Key: "spf", Label: "SPF", State: checks.OK, Text: "Present"},
		{Key: "dkim", Label: "DKIM", State: checks.OK, Text: "Present"},
		{Key: "dmarc", Label: "DMARC", State: checks.Bad, Text: "Missing"},
		{Key: "ptr", Label: "PTR", State: checks.Unknown, Text: "Could not check"},
	}
	return st, &system.Demo{Sizes: sizes}, band, nil
}

// demoMail starts the in-memory mail server behind the demo webmail: every active
// mailbox signs in with the demo password, and one of them has mail to read.
func demoMail() (*webmail.MemServer, error) {
	mem, err := webmail.StartMemServer()
	if err != nil {
		return nil, err
	}
	for _, b := range demoBoxes {
		if b.off {
			continue
		}
		if err := mem.AddUser(b.name+"@example.com", demoPassword); err != nil {
			return nil, err
		}
	}
	me := []webmail.Addr{{Name: "Avion Admin", Email: demoMailbox}}
	now := time.Now()
	for _, m := range []struct {
		ago    time.Duration
		folder string
		seen   bool
		o      webmail.Outgoing
	}{
		{90 * time.Hour, "INBOX", true, webmail.Outgoing{
			From: webmail.Addr{Name: "Example Billing", Email: "billing@example.com"}, To: me,
			Subject: "October billing summary",
			Text:    "Hello,\n\nI've attached the October billing summary. All 14 invoices have been paid.\n\nBest,\nBilling Team",
			Files:   []webmail.File{{Name: "october-billing.csv", Type: "text/csv", Data: []byte("invoice,amount,status\nINV-1001,1250000,paid\nINV-1002,480000,paid\n")}},
		}},
		{52 * time.Hour, "INBOX", true, webmail.Outgoing{
			From: webmail.Addr{Name: "Dewi Lestari", Email: "dewi@example.com"}, To: me,
			Cc:      []webmail.Addr{{Name: "Example Support", Email: "hello@example.com"}},
			Subject: "Next week's meeting",
			Text:    "Hi Admin,\n\nCould we move the meeting to Thursday at 10 a.m.? I've already booked the room.\n\nThanks,\nDewi",
		}},
		{20 * time.Hour, "INBOX", false, webmail.Outgoing{
			From: webmail.Addr{Name: "Weekly Newsletter", Email: "newsletter@example.com"}, To: me,
			Subject: "This week's news: three new features",
			Text:    "Three new features this week. Open the HTML version to read more.",
			HTML: `<table width="100%" cellpadding="0" cellspacing="0"><tr><td style="padding:16px;background:#f3f5fa">` +
				`<img src="https://example.com/header.png" width="480" alt="Weekly Newsletter">` +
				`<h2 style="color:#14254a">Three new features this week</h2>` +
				`<p>This email contains a remote image. Avion <b>loads it only with your permission</b> ` +
				`because loading it can tell the sender you opened the email.</p>` +
				`<ul><li>New panel for mailbox owners</li><li>Address book</li><li>Email signatures</li></ul>` +
				`<p><a href="https://example.com/news">Read more</a></p></td></tr></table>`,
		}},
		{3 * time.Hour, "INBOX", false, webmail.Outgoing{
			From: webmail.Addr{Name: "Bima Sakti", Email: "bima@example.com"}, To: me,
			Subject: "Re: VPN access for the new team",
			Text:    "I tested the connection and it works. Two people are still waiting for accounts.\n\n> The VPN accounts for the new team are ready. Please try signing in.",
		}},
		{40 * time.Minute, "INBOX", false, webmail.Outgoing{
			From: webmail.Addr{Name: "Example Dev", Email: "dev@example.com"}, To: me,
			Subject: "Tonight's build failed during testing",
			Text:    "Build 412 stopped during testing. Three of 218 tests failed. The log is attached.",
			Files:   []webmail.File{{Name: "build-412.log", Type: "text/plain", Data: []byte("218 tests, 3 failures\n")}},
		}},
		{30 * time.Hour, "Sent", true, webmail.Outgoing{
			From: me[0], To: []webmail.Addr{{Name: "Bima Sakti", Email: "bima@example.com"}},
			Subject: "VPN access for the new team",
			Text:    "Hi Bima,\n\nThe VPN accounts for the new team are ready. Please try signing in.\n\nBest,\nAdmin",
		}},
		{6 * time.Hour, "Junk", false, webmail.Outgoing{
			From: webmail.Addr{Name: "Grand Prize", Email: "promo@example.com"}, To: me,
			Subject: "Congratulations, you've been selected",
			Text:    "Click this link to claim your prize.",
		}},
	} {
		m.o.Date = now.Add(-m.ago)
		raw, err := m.o.Build(true)
		if err != nil {
			return nil, err
		}
		var flags []imap.Flag
		if m.seen {
			flags = append(flags, imap.FlagSeen)
		}
		if !mem.Put(demoMailbox, m.folder, raw, now.Add(-m.ago), flags...) {
			return nil, fmt.Errorf("demo: could not save sample message to %s", m.folder)
		}
	}
	return mem, nil
}
