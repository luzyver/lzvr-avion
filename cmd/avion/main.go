// Command avion runs the Avion panel: admin accounts, domains, mailboxes and aliases
// of a Postfix + Dovecot mail server, managed from one place.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/luzyver/lzvr-avion/deploy"
	"github.com/luzyver/lzvr-avion/internal/api"
	"github.com/luzyver/lzvr-avion/internal/auth"
	"github.com/luzyver/lzvr-avion/internal/checks"
	"github.com/luzyver/lzvr-avion/internal/store"
	"github.com/luzyver/lzvr-avion/internal/system"
	"github.com/luzyver/lzvr-avion/internal/webmail"
	"github.com/luzyver/lzvr-avion/web"
)

var version = "dev"

type config struct {
	listen, mailDSN, panelDSN, mailHost, tlsAddr, selector, mailRoot string
	imapAddr, smtpAddr                                               string
	maxMessage                                                       int
	webmail, demo                                                    bool
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(key)); err == nil && n > 0 {
		return n
	}
	return def
}

func main() {
	var cfg config
	fl := flag.NewFlagSet("avion", flag.ExitOnError)
	fl.StringVar(&cfg.listen, "listen", env("AVION_LISTEN", "127.0.0.1:8971"), "Panel listen address")
	fl.StringVar(&cfg.mailHost, "mail-host", env("AVION_MAIL_HOST", "mail.example.com"), "Mail server hostname for MX, PTR, and certificate checks")
	fl.StringVar(&cfg.tlsAddr, "tls-addr", env("AVION_TLS_ADDR", "127.0.0.1:993"), "IMAPS address used to check the certificate")
	fl.StringVar(&cfg.selector, "dkim-selector", env("AVION_DKIM_SELECTOR", "mail"), "DKIM selector")
	fl.StringVar(&cfg.mailRoot, "mail-root", env("AVION_MAIL_ROOT", "/var/vmail"), "Maildir root (<root>/<domain>/<name>)")
	fl.BoolVar(&cfg.webmail, "webmail", env("AVION_WEBMAIL", "on") != "off", "Allow mailbox owners to sign in and read their mail in the panel")
	fl.StringVar(&cfg.imapAddr, "imap-addr", env("AVION_IMAP_ADDR", "127.0.0.1:993"), "IMAPS address for webmail")
	fl.StringVar(&cfg.smtpAddr, "smtp-addr", env("AVION_SMTP_ADDR", "127.0.0.1:587"), "SMTP submission address (STARTTLS) for webmail")
	fl.IntVar(&cfg.maxMessage, "max-message", envInt("AVION_MAX_MESSAGE_MB", 10), "Maximum size of a message composed in the panel, in MB")
	fl.BoolVar(&cfg.demo, "demo", false, "Run with in-memory sample data without accessing the database or mail server")
	fl.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: avion [options] [serve | setup [--check] | migrate | recovery <email> | admin add <name|email> | admin password <name> | version]\n\n")
		fl.PrintDefaults()
		fmt.Fprintf(os.Stderr, "\nSet the database connections with the AVION_MAIL_DSN and AVION_PANEL_DSN environment variables.\nExample: avion:<password>@tcp(127.0.0.1:3306)/mailserver\n")
	}
	_ = fl.Parse(os.Args[1:])
	// DSNs carry a password: environment only, never a flag that shows up in ps.
	cfg.mailDSN, cfg.panelDSN = os.Getenv("AVION_MAIL_DSN"), os.Getenv("AVION_PANEL_DSN")

	var err error
	switch cmd := fl.Arg(0); cmd {
	case "", "serve":
		err = serve(cfg)
	case "setup":
		err = deploy.Setup(fl.Args()[1:])
	case "migrate":
		err = migrate(cfg)
	case "admin":
		err = admin(cfg, fl.Arg(1), fl.Arg(2))
	case "recovery":
		err = issueRecovery(cfg, fl.Arg(1))
	case "version":
		fmt.Println("avion", version)
	default:
		fl.Usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "avion:", err)
		os.Exit(1)
	}
}

func issueRecovery(cfg config, email string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	if !system.ValidAddress(email) {
		return errors.New("usage: avion recovery <email>")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	token, _, err := auth.NewToken()
	if err != nil {
		return err
	}
	code := fmt.Sprintf("%d.%s", time.Now().Add(15*time.Minute).Unix(), token)
	if err := st.IssueRecovery(ctx, email, auth.HashToken(code)); err != nil {
		return err
	}
	fmt.Println(code)
	return nil
}

func openStore(ctx context.Context, cfg config) (*store.MySQL, error) {
	if cfg.mailDSN == "" || cfg.panelDSN == "" {
		return nil, errors.New("set AVION_MAIL_DSN and AVION_PANEL_DSN or run with -demo")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return store.OpenMySQL(ctx, cfg.mailDSN, cfg.panelDSN)
}

func serve(cfg config) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := &api.Server{MailHost: cfg.mailHost, Demo: cfg.demo, MaxMessage: int64(cfg.maxMessage) << 20}
	if cfg.demo {
		st, mail, band, err := demoData()
		if err != nil {
			return err
		}
		srv.Store, srv.Mail, srv.Checks = st, mail, band
		log.Printf("demo mode: using in-memory sample data. Sign in with %s / %s", demoUser, demoPassword)
		if cfg.webmail {
			mem, err := demoMail()
			if err != nil {
				return err
			}
			defer mem.Close()
			imap := mem.Config()
			srv.IMAP, srv.Sender = &imap, mem
			log.Printf("demo mode: sign in to webmail with %s / %s", demoMailbox, demoPassword)
		}
	} else {
		st, err := openStore(ctx, cfg)
		if err != nil {
			return err
		}
		defer st.Close()
		ok, err := st.MailboxSchemaReady(ctx)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("database is not initialized: run `avion migrate`")
		}
		n, err := st.CountAdmins(ctx)
		if err != nil {
			return fmt.Errorf("panel database is not initialized (run `avion migrate`): %w", err)
		}
		if n == 0 {
			log.Printf("no admin accounts yet. Create one with `avion admin add <name>`")
		}
		srv.Store = st
		srv.Mail = &system.Maildirs{Root: cfg.mailRoot}
		srv.Checks = checks.Live{MailHost: cfg.mailHost, TLSAddr: cfg.tlsAddr, Selector: cfg.selector}
		if cfg.webmail {
			srv.IMAP = &webmail.Config{Addr: cfg.imapAddr, TLS: true, ServerName: cfg.mailHost}
			srv.Sender = webmail.SMTP{Addr: cfg.smtpAddr, ServerName: cfg.mailHost}
		}
	}

	if ui, err := fs.Sub(web.Build, "build"); err == nil {
		if _, err := fs.Stat(ui, "index.html"); err == nil {
			srv.UI = ui
		}
	}

	hs := &http.Server{
		Addr:              cfg.listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		// Long enough to upload or download an attachment over a slow line.
		ReadTimeout:  5 * time.Minute,
		WriteTimeout: 5 * time.Minute,
		IdleTimeout:  2 * time.Minute,
	}
	errc := make(chan error, 1)
	go func() { errc <- hs.ListenAndServe() }()
	log.Printf("Avion %s listening at http://%s", version, cfg.listen)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return hs.Shutdown(shut)
}

func migrate(cfg config) error {
	ctx := context.Background()
	st, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	done, err := st.Migrate(ctx)
	for _, line := range done {
		fmt.Println("-", line)
	}
	return err
}

// admin creates an admin or resets one's password from the server's shell. The first
// admin is made this way: the panel has no open sign-up page to forget about.
func admin(cfg config, sub, name string) error {
	name = strings.ToLower(strings.TrimSpace(name))
	if (sub != "add" && sub != "password") || name == "" {
		return errors.New("usage: avion admin add <name> | avion admin password <name>")
	}
	ctx := context.Background()
	st, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()

	var existing store.Admin
	if sub == "password" {
		if existing, err = st.AdminByName(ctx, name); err != nil {
			return fmt.Errorf("admin %s: %w", name, err)
		}
	}
	// A mailbox address is made an admin without a password: its owner signs in with
	// the mailbox password.
	if strings.Contains(name, "@") {
		if sub == "password" {
			return errors.New("this account uses the mailbox password. Use `avion recovery " + name + "`")
		}
		if _, err := st.MailboxByEmail(ctx, name); err != nil {
			return fmt.Errorf("mailbox %s: %w", name, err)
		}
		if _, err := st.CreateAdmin(ctx, name, ""); err != nil {
			return fmt.Errorf("admin %s: %w", name, err)
		}
		st.AddAudit(ctx, store.AuditEntry{Actor: "cli", Action: "admin.create", Target: name, Detail: "Created with the avion admin command. The admin signs in with the mailbox password."})
		fmt.Println("admin", name, "created. Sign in with the mailbox password.")
		return nil
	}
	pw, err := readPassword()
	if err != nil {
		return err
	}
	if len(pw) < auth.MinPasswordLen {
		return fmt.Errorf("password must be at least %d characters long", auth.MinPasswordLen)
	}
	hash, err := auth.HashPassword(pw)
	if err != nil {
		return err
	}
	if sub == "add" {
		if _, err := st.CreateAdmin(ctx, name, hash); err != nil {
			return fmt.Errorf("admin %s: %w", name, err)
		}
		st.AddAudit(ctx, store.AuditEntry{Actor: "cli", Action: "admin.create", Target: name, Detail: "Created with the avion admin command"})
		fmt.Println("admin", name, "created")
		return nil
	}
	if err := st.SetAdminPassword(ctx, existing.ID, hash); err != nil {
		return err
	}
	st.DeleteAdminSessions(ctx, existing.ID)
	st.AddAudit(ctx, store.AuditEntry{Actor: "cli", Action: "admin.password", Target: name, Detail: "Changed via the avion admin command"})
	fmt.Println("password", name, "changed. All sessions were signed out.")
	return nil
}

// readPassword asks twice on a terminal, or takes one line from a pipe.
func readPassword() (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return "", errors.New("could not read the password from stdin")
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	fmt.Fprint(os.Stderr, "Password: ")
	a, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	fmt.Fprint(os.Stderr, "Confirm password: ")
	b, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	if string(a) != string(b) {
		return "", errors.New("passwords do not match")
	}
	return string(a), nil
}
