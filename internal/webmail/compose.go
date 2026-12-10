package webmail

import (
	"bytes"
	"crypto/tls"
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"time"

	"github.com/emersion/go-message/mail"
)

// MaxRecipients is how many addresses one message may go to.
const MaxRecipients = 50

// File is an attachment of a message being written.
type File struct {
	Name string
	Type string
	Data []byte
}

// Outgoing is a message the owner wrote.
type Outgoing struct {
	From       Addr
	To, Cc     []Addr
	Bcc        []Addr
	Subject    string
	Text       string
	HTML       string // optional; Text is then its plain alternative
	InReplyTo  string
	References []string
	Answers    *Ref // drafts only: the message a saved reply answers, read back when it is reopened
	Files      []File
	Date       time.Time // when it was written; now if left zero

	id string // Message-ID, made on the first Build so that every copy carries the same
}

// Recipients are the addresses the message is handed to.
func (o *Outgoing) Recipients() []string {
	var out []string
	for _, list := range [][]Addr{o.To, o.Cc, o.Bcc} {
		for _, x := range list {
			out = append(out, x.Email)
		}
	}
	return out
}

// ParseAddrs reads what the owner typed in a To, Cc or Bcc field.
func ParseAddrs(s string) ([]Addr, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, ";", ","))
	s = strings.TrimRight(s, ", ")
	if s == "" {
		return []Addr{}, nil
	}
	if strings.ContainsAny(s, "\r\n") {
		return nil, Invalid("email addresses cannot contain line breaks")
	}
	list, err := mail.ParseAddressList(s)
	if err != nil {
		return nil, Invalid(badAddr(s))
	}
	out := make([]Addr, 0, len(list))
	for _, x := range list {
		at := strings.LastIndex(x.Address, "@")
		if at < 1 || !strings.Contains(x.Address[at+1:], ".") {
			return nil, Invalid(fmt.Sprintf(`"%s" is not a complete email address. Use the form name@example.com`, clipAddr(x.Address)))
		}
		out = append(out, Addr{Name: x.Name, Email: x.Address})
	}
	return out, nil
}

// badAddr names the first piece of an address list that does not read as an address.
func badAddr(s string) string {
	var pieces []string
	quoted, start := false, 0
	for i, r := range s {
		switch {
		case r == '"':
			quoted = !quoted
		case r == ',' && !quoted:
			pieces = append(pieces, s[start:i])
			start = i + 1
		}
	}
	pieces = append(pieces, s[start:])
	for _, p := range pieces {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, err := mail.ParseAddress(p); err != nil {
			return fmt.Sprintf(`"%s" is not a valid email address. Use the form name@example.com`, clipAddr(p))
		}
	}
	return "Check the email addresses: one of them is not valid"
}

func clipAddr(s string) string {
	if r := []rune(s); len(r) > 80 {
		return string(r[:80]) + "…"
	}
	return s
}

func mailAddrs(list []Addr) []*mail.Address {
	out := make([]*mail.Address, len(list))
	for i, x := range list {
		out[i] = &mail.Address{Name: x.Name, Address: x.Email}
	}
	return out
}

// Build renders the message. The Bcc line is only written into the owner's own copy
// (bcc true), never into what the recipients get.
func (o *Outgoing) Build(bcc bool) ([]byte, error) {
	var h mail.Header
	if o.Date.IsZero() {
		o.Date = time.Now()
	}
	h.SetDate(o.Date)
	h.SetAddressList("From", mailAddrs([]Addr{o.From}))
	if len(o.To) > 0 {
		h.SetAddressList("To", mailAddrs(o.To))
	}
	if len(o.Cc) > 0 {
		h.SetAddressList("Cc", mailAddrs(o.Cc))
	}
	if bcc && len(o.Bcc) > 0 {
		h.SetAddressList("Bcc", mailAddrs(o.Bcc))
	}
	h.SetSubject(o.Subject)
	host := "localhost"
	if at := strings.LastIndex(o.From.Email, "@"); at >= 0 {
		host = o.From.Email[at+1:]
	}
	if o.id == "" {
		if err := h.GenerateMessageIDWithHostname(host); err != nil {
			return nil, err
		}
		o.id, _ = h.MessageID()
	} else {
		h.SetMessageID(o.id)
	}
	if o.InReplyTo != "" {
		h.SetMsgIDList("In-Reply-To", []string{o.InReplyTo})
	}
	if len(o.References) > 0 {
		h.SetMsgIDList("References", o.References)
	}
	if o.Answers != nil && o.Answers.UID != 0 && o.Answers.Folder != "" {
		h.SetText(answersHeader, fmt.Sprintf("%d %s", o.Answers.UID, o.Answers.Folder))
	}
	h.Set("X-Mailer", "Avion")

	text := strings.ReplaceAll(strings.ReplaceAll(o.Text, "\r\n", "\n"), "\n", "\r\n")
	var buf bytes.Buffer
	inline := func(ctype string) mail.InlineHeader {
		var ih mail.InlineHeader
		ih.SetContentType(ctype, map[string]string{"charset": "utf-8"})
		return ih
	}
	write := func(w interface {
		Write([]byte) (int, error)
		Close() error
	}, err error, body string) error {
		if err != nil {
			return err
		}
		if _, err := w.Write([]byte(body)); err != nil {
			return err
		}
		return w.Close()
	}
	html := ""
	if o.HTML != "" {
		html = "<html><body>" + o.HTML + "</body></html>"
	}

	if len(o.Files) == 0 && html == "" {
		h.SetContentType("text/plain", map[string]string{"charset": "utf-8"})
		w, err := mail.CreateSingleInlineWriter(&buf, h)
		if err := write(w, err, text); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	}
	if len(o.Files) == 0 {
		iw, err := mail.CreateInlineWriter(&buf, h)
		if err != nil {
			return nil, err
		}
		w, err := iw.CreatePart(inline("text/plain"))
		if err := write(w, err, text); err != nil {
			return nil, err
		}
		w, err = iw.CreatePart(inline("text/html"))
		if err := write(w, err, html); err != nil {
			return nil, err
		}
		if err := iw.Close(); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	}

	mw, err := mail.CreateWriter(&buf, h)
	if err != nil {
		return nil, err
	}
	if html == "" {
		w, err := mw.CreateSingleInline(inline("text/plain"))
		if err := write(w, err, text); err != nil {
			return nil, err
		}
	} else {
		iw, err := mw.CreateInline()
		if err != nil {
			return nil, err
		}
		w, err := iw.CreatePart(inline("text/plain"))
		if err := write(w, err, text); err != nil {
			return nil, err
		}
		w, err = iw.CreatePart(inline("text/html"))
		if err := write(w, err, html); err != nil {
			return nil, err
		}
		if err := iw.Close(); err != nil {
			return nil, err
		}
	}
	for _, f := range o.Files {
		var ah mail.AttachmentHeader
		ctype := f.Type
		if ctype == "" || strings.ContainsAny(ctype, "\r\n") {
			ctype = "application/octet-stream"
		}
		ah.Set("Content-Type", ctype)
		ah.SetFilename(f.Name)
		w, err := mw.CreateAttachment(ah)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(f.Data); err != nil {
			return nil, err
		}
		if err := w.Close(); err != nil {
			return nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Sender hands a finished message to the mail server on behalf of its owner.
type Sender interface {
	Send(user, pass, from string, to []string, raw []byte) error
}

// SMTP submits through the server's submission port, logged in as the owner, so the
// usual checks (sender must match the login, DKIM signing) apply to panel mail too.
type SMTP struct {
	Addr       string // host:port, normally 127.0.0.1:587
	ServerName string // name the certificate must carry
}

func (s SMTP) Send(user, pass, from string, to []string, raw []byte) error {
	conn, err := net.DialTimeout("tcp", s.Addr, 10*time.Second)
	if err != nil {
		return fmt.Errorf("smtp %s: %w", s.Addr, err)
	}
	conn.SetDeadline(time.Now().Add(2 * time.Minute))
	c, err := smtp.NewClient(conn, s.ServerName)
	if err != nil {
		conn.Close()
		return fmt.Errorf("smtp %s: %w", s.Addr, err)
	}
	defer c.Close()
	if err := c.StartTLS(&tls.Config{ServerName: s.ServerName, MinVersion: tls.VersionTLS12}); err != nil {
		return fmt.Errorf("smtp starttls: %w", err)
	}
	if err := c.Auth(smtp.PlainAuth("", user, pass, s.ServerName)); err != nil {
		return fmt.Errorf("smtp login: %w", err)
	}
	if err := c.Mail(from); err != nil {
		return rejected(err)
	}
	for _, rcpt := range to {
		if err := c.Rcpt(rcpt); err != nil {
			return rejected(fmt.Errorf("%s: %w", rcpt, err))
		}
	}
	w, err := c.Data()
	if err != nil {
		return rejected(err)
	}
	if _, err := w.Write(raw); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return rejected(err)
	}
	return c.Quit()
}

// Rejected is the mail server refusing a message; its answer is shown to the owner.
type Rejected struct{ Err error }

func (e Rejected) Error() string { return e.Err.Error() }
func (e Rejected) Unwrap() error { return e.Err }

func rejected(err error) error { return Rejected{err} }
