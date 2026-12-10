// Package webmail lets a mailbox owner read and send mail from the panel. It talks
// IMAP to Dovecot as that owner, so Avion never reads a Maildir on its own.
package webmail

import (
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message/charset"
)

var (
	// ErrAuth is a login the IMAP server refused.
	ErrAuth = errors.New("webmail: incorrect email address or password")
	// ErrNotFound is a folder or message that is not there (any more).
	ErrNotFound = errors.New("webmail: not found")
	// ErrTooLarge is a message too big to open in the panel.
	ErrTooLarge = errors.New("webmail: message too large")
)

// Invalid is a request the owner can fix; its text is shown as is.
type Invalid string

func (e Invalid) Error() string { return string(e) }

// Config says where the IMAP server is.
type Config struct {
	Addr       string // host:port
	TLS        bool   // implicit TLS (port 993); off only for the in-process demo server
	ServerName string // name the certificate must carry
}

// Folder roles. A folder without a role is one the owner made.
const (
	RoleInbox   = "inbox"
	RoleDrafts  = "drafts"
	RoleSent    = "sent"
	RoleJunk    = "junk"
	RoleTrash   = "trash"
	RoleArchive = "archive"
)

var roleOrder = []string{RoleInbox, RoleDrafts, RoleSent, RoleJunk, RoleTrash, RoleArchive}

// roleNames are the folder names taken for a role when the server does not mark it.
var roleNames = map[string]string{
	"drafts": RoleDrafts, "draft": RoleDrafts,
	"sent": RoleSent, "sent messages": RoleSent, "sent items": RoleSent,
	"junk": RoleJunk, "spam": RoleJunk,
	"trash": RoleTrash, "deleted messages": RoleTrash, "deleted items": RoleTrash,
	"archive": RoleArchive,
}

// created are the folders every mailbox gets on first login.
var created = []struct {
	name string
	role string
	attr imap.MailboxAttr
}{
	{"Drafts", RoleDrafts, imap.MailboxAttrDrafts},
	{"Sent", RoleSent, imap.MailboxAttrSent},
	{"Junk", RoleJunk, imap.MailboxAttrJunk},
	{"Trash", RoleTrash, imap.MailboxAttrTrash},
}

type Folder struct {
	Name   string `json:"name"`
	Role   string `json:"role"`
	Total  uint32 `json:"total"`
	Unseen uint32 `json:"unseen"`
}

// Account is one owner's IMAP connection. It is opened at login and reopened when the
// server has dropped it; calls are serialised.
type Account struct {
	cfg  Config
	user string

	mu       sync.Mutex
	pass     string
	c        *imapclient.Client
	selected string
	total    uint32
	delim    string
	last     *parsed // the message opened last, kept for its picture and attachment requests
	used     time.Time
}

// Login opens the connection and makes sure the standard folders exist.
func Login(cfg Config, user, pass string) (*Account, error) {
	a := &Account{cfg: cfg, user: user, pass: pass}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.connect(); err != nil {
		return nil, err
	}
	if _, err := a.folders(true); err != nil {
		a.drop()
		return nil, err
	}
	return a, nil
}

func (a *Account) User() string { return a.user }

// Password is what the owner logged in with; sending mail needs it again.
func (a *Account) Password() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.pass
}

// SetPassword follows a password change, so that a reconnect still gets in.
func (a *Account) SetPassword(pass string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pass = pass
}

func (a *Account) Close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.c != nil {
		a.c.Logout()
	}
	a.drop()
}

// Rest closes a connection nobody used for a while; the next call opens a new one.
// It keeps a quiet tab from holding a Dovecot process.
func (a *Account) Rest(idle time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.c != nil && time.Since(a.used) > idle {
		a.c.Logout()
		a.drop()
	}
}

func (a *Account) drop() {
	if a.c != nil {
		a.c.Close()
	}
	a.c, a.selected, a.last = nil, "", nil
}

func (a *Account) connect() error {
	opts := &imapclient.Options{WordDecoder: &mime.WordDecoder{CharsetReader: charset.Reader}}
	var c *imapclient.Client
	var err error
	if a.cfg.TLS {
		opts.TLSConfig = &tls.Config{ServerName: a.cfg.ServerName, MinVersion: tls.VersionTLS12}
		c, err = imapclient.DialTLS(a.cfg.Addr, opts)
	} else {
		c, err = imapclient.DialInsecure(a.cfg.Addr, opts)
	}
	if err != nil {
		return fmt.Errorf("imap %s: %w", a.cfg.Addr, err)
	}
	if err := c.Login(a.user, a.pass).Wait(); err != nil {
		c.Close()
		var ie *imap.Error
		if errors.As(err, &ie) {
			return ErrAuth
		}
		return fmt.Errorf("imap login: %w", err)
	}
	a.c, a.selected = c, ""
	return nil
}

// do runs f on a live connection. When the server had closed it (Dovecot does after
// half an hour of silence) it reconnects and runs f once more.
func (a *Account) do(f func(c *imapclient.Client) error) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.used = time.Now()
	if a.closed() {
		a.drop()
		if err := a.connect(); err != nil {
			return err
		}
	}
	err := f(a.c)
	if err == nil || !a.closed() {
		return wrap(err)
	}
	a.drop()
	if err := a.connect(); err != nil {
		return err
	}
	return wrap(f(a.c))
}

func (a *Account) closed() bool {
	if a.c == nil {
		return true
	}
	select {
	case <-a.c.Closed():
		return true
	default:
		return false
	}
}

// wrap turns the server's "no such mailbox" into ErrNotFound.
func wrap(err error) error {
	var ie *imap.Error
	if errors.As(err, &ie) && (ie.Code == imap.ResponseCodeNonExistent || ie.Code == imap.ResponseCodeTryCreate) {
		return ErrNotFound
	}
	return err
}

// sel selects folder unless it already is; fresh forces a new SELECT to learn the
// current message count.
func (a *Account) sel(c *imapclient.Client, folder string, fresh bool) error {
	if a.selected == folder && !fresh {
		return nil
	}
	data, err := c.Select(folder, nil).Wait()
	if err != nil {
		a.selected = ""
		var ie *imap.Error
		if errors.As(err, &ie) {
			return ErrNotFound
		}
		return err
	}
	a.selected, a.total = folder, data.NumMessages
	return nil
}

// Folders lists the owner's folders: the standard ones first, then the rest by name.
func (a *Account) Folders() ([]Folder, error) {
	var out []Folder
	err := a.do(func(*imapclient.Client) (err error) {
		out, err = a.folders(false)
		return err
	})
	return out, err
}

func (a *Account) folders(create bool) ([]Folder, error) {
	c := a.c
	status := &imap.StatusOptions{NumMessages: true, NumUnseen: true}
	opts := &imap.ListOptions{}
	caps := c.Caps()
	if caps.Has(imap.CapSpecialUse) || caps.Has(imap.CapIMAP4rev2) {
		opts.ReturnSpecialUse = true
	}
	if caps.Has(imap.CapListStatus) || caps.Has(imap.CapIMAP4rev2) {
		opts.ReturnStatus = status
	}
	list, err := c.List("", "*", opts).Collect()
	if err != nil {
		return nil, err
	}
	var out []Folder
	taken := map[string]bool{}
	for pass := 0; pass < 2; pass++ { // marked roles win over names
		for _, d := range list {
			if slices.Contains(d.Attrs, imap.MailboxAttrNoSelect) || slices.Contains(d.Attrs, imap.MailboxAttrNonExistent) {
				continue
			}
			if d.Delim != 0 {
				a.delim = string(d.Delim)
			}
			role := ""
			if pass == 0 {
				role = attrRole(d)
				if role == "" {
					continue
				}
			} else {
				if attrRole(d) != "" {
					continue
				}
				role = roleNames[strings.ToLower(d.Mailbox)]
			}
			if taken[role] {
				role = ""
			}
			if role != "" {
				taken[role] = true
			}
			f := Folder{Name: d.Mailbox, Role: role}
			if d.Status != nil {
				if d.Status.NumMessages != nil {
					f.Total = *d.Status.NumMessages
				}
				if d.Status.NumUnseen != nil {
					f.Unseen = *d.Status.NumUnseen
				}
			} else if st, err := c.Status(d.Mailbox, status).Wait(); err == nil {
				if st.NumMessages != nil {
					f.Total = *st.NumMessages
				}
				if st.NumUnseen != nil {
					f.Unseen = *st.NumUnseen
				}
			}
			out = append(out, f)
		}
	}
	if create {
		made := false
		for _, want := range created {
			if taken[want.role] {
				continue
			}
			var o *imap.CreateOptions
			if caps.Has(imap.CapCreateSpecialUse) {
				o = &imap.CreateOptions{SpecialUse: []imap.MailboxAttr{want.attr}}
			}
			if err := c.Create(want.name, o).Wait(); err == nil {
				c.Subscribe(want.name).Wait()
				made = true
			}
		}
		if made {
			return a.folders(false)
		}
	}
	slices.SortStableFunc(out, func(x, y Folder) int {
		rx, ry := roleRank(x.Role), roleRank(y.Role)
		if rx != ry {
			return rx - ry
		}
		return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
	})
	return out, nil
}

func attrRole(d *imap.ListData) string {
	if strings.EqualFold(d.Mailbox, "INBOX") {
		return RoleInbox
	}
	for _, at := range d.Attrs {
		switch at {
		case imap.MailboxAttrDrafts:
			return RoleDrafts
		case imap.MailboxAttrSent:
			return RoleSent
		case imap.MailboxAttrJunk:
			return RoleJunk
		case imap.MailboxAttrTrash:
			return RoleTrash
		case imap.MailboxAttrArchive:
			return RoleArchive
		}
	}
	return ""
}

func roleRank(role string) int {
	if i := slices.Index(roleOrder, role); i >= 0 {
		return i
	}
	return len(roleOrder)
}

// role finds the folder that plays a role, such as the trash.
func (a *Account) role(role string) (string, error) {
	list, err := a.folders(false)
	if err != nil {
		return "", err
	}
	for _, f := range list {
		if f.Role == role {
			return f.Name, nil
		}
	}
	return "", ErrNotFound
}

// own checks that name is a folder the owner made: the standard ones stay as they are.
func (a *Account) own(name string) error {
	list, err := a.folders(false)
	if err != nil {
		return err
	}
	for _, f := range list {
		if f.Name == name {
			if f.Role != "" {
				return Invalid("built-in folders cannot be renamed or deleted")
			}
			return nil
		}
	}
	return ErrNotFound
}

func (a *Account) folderName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 60 {
		return "", Invalid("folder names must be 1 to 60 characters long")
	}
	if strings.ContainsFunc(name, func(r rune) bool {
		return unicode.IsControl(r) || strings.ContainsRune(`*%"\/.`, r)
	}) || (a.delim != "" && strings.Contains(name, a.delim)) {
		return "", Invalid(`folder names cannot contain periods, slashes, quotation marks, * or %`)
	}
	if roleNames[strings.ToLower(name)] != "" || strings.EqualFold(name, "INBOX") {
		return "", Invalid("that name is reserved for a built-in folder")
	}
	return name, nil
}

func (a *Account) CreateFolder(name string) error {
	return a.do(func(c *imapclient.Client) error {
		name, err := a.folderName(name)
		if err != nil {
			return err
		}
		if err := c.Create(name, nil).Wait(); err != nil {
			var ie *imap.Error
			if errors.As(err, &ie) {
				return Invalid("folder " + name + " already exists")
			}
			return err
		}
		c.Subscribe(name).Wait()
		return nil
	})
}

func (a *Account) RenameFolder(old, name string) error {
	return a.do(func(c *imapclient.Client) error {
		if err := a.own(old); err != nil {
			return err
		}
		name, err := a.folderName(name)
		if err != nil {
			return err
		}
		a.selected, a.last = "", nil
		if err := c.Rename(old, name, nil).Wait(); err != nil {
			var ie *imap.Error
			if errors.As(err, &ie) {
				return Invalid("folder " + name + " already exists")
			}
			return err
		}
		c.Subscribe(name).Wait()
		return nil
	})
}

// DeleteFolder removes a folder the owner made, with the messages in it.
func (a *Account) DeleteFolder(name string) error {
	return a.do(func(c *imapclient.Client) error {
		if err := a.own(name); err != nil {
			return err
		}
		a.last = nil
		if a.selected == name {
			// A selected folder cannot be deleted on every server.
			if err := a.sel(c, "INBOX", true); err != nil {
				return err
			}
		}
		return c.Delete(name).Wait()
	})
}
