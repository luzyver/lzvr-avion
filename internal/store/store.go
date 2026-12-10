// Package store is Avion's data: mail accounts in the mail server's own database and
// the panel's admins, sessions and audit log in a separate one.
package store

import (
	"context"
	"errors"
	"time"
)

var (
	// ErrNotFound is returned when a row does not exist.
	ErrNotFound = errors.New("not found")
	// ErrExists is returned when a unique value is already taken.
	ErrExists = errors.New("already exists")
)

type Admin struct {
	ID           int64     `json:"id"`
	Username     string    `json:"username"`
	PasswordHash string    `json:"-"`
	CreatedAt    time.Time `json:"createdAt"`
}

type Domain struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Mailboxes int    `json:"mailboxes"`
	Aliases   int    `json:"aliases"`
}

type Mailbox struct {
	ID       int64  `json:"id"`
	DomainID int64  `json:"domainId"`
	Email    string `json:"email"`
	Active   bool   `json:"active"`
}

type Alias struct {
	ID          int64  `json:"id"`
	DomainID    int64  `json:"domainId"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
}

type AuditEntry struct {
	ID     int64     `json:"id"`
	At     time.Time `json:"at"`
	Actor  string    `json:"actor"`
	Action string    `json:"action"` // Stable event code stored in the database and returned by the API.
	Target string    `json:"target"`
	Detail string    `json:"detail"`
	IP     string    `json:"ip"`
}

// MailPrefs is what a mailbox owner set for the webmail.
type MailPrefs struct {
	Name         string `json:"name"`         // shown as the sender's name
	Signature    string `json:"signature"`    // plain text, added under new messages
	RemoteImages bool   `json:"remoteImages"` // load pictures from the internet without asking
}

// Contact is one entry of a mailbox owner's address book.
type Contact struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// Store is everything the panel reads and writes. MySQL implements it for the real
// server; Memory for tests and the demo mode.
type Store interface {
	CountAdmins(ctx context.Context) (int, error)
	ListAdmins(ctx context.Context) ([]Admin, error)
	AdminByID(ctx context.Context, id int64) (Admin, error)
	AdminByName(ctx context.Context, name string) (Admin, error)
	CreateAdmin(ctx context.Context, name, hash string) (int64, error)
	SetAdminPassword(ctx context.Context, id int64, hash string) error
	DeleteAdmin(ctx context.Context, id int64) error

	CreateSession(ctx context.Context, tokenHash string, adminID int64, expires time.Time) error
	SessionAdmin(ctx context.Context, tokenHash string) (Admin, error)
	DeleteSession(ctx context.Context, tokenHash string) error
	DeleteAdminSessions(ctx context.Context, adminID int64) error
	PurgeSessions(ctx context.Context) error

	ListDomains(ctx context.Context) ([]Domain, error)
	DomainByID(ctx context.Context, id int64) (Domain, error)
	DomainByName(ctx context.Context, name string) (Domain, error)
	CreateDomain(ctx context.Context, name string) (int64, error)
	DeleteDomain(ctx context.Context, id int64) error

	ListMailboxes(ctx context.Context) ([]Mailbox, error)
	MailboxByID(ctx context.Context, id int64) (Mailbox, error)
	MailboxByEmail(ctx context.Context, email string) (Mailbox, error)
	CreateMailbox(ctx context.Context, domainID int64, email, hash string) (int64, error)
	RecoveryMailbox(ctx context.Context, email, digest string) (int64, error)
	RedeemRecovery(ctx context.Context, id int64, digest, hash string) error
	SetMailboxPassword(ctx context.Context, id int64, hash string) error
	SetMailboxActive(ctx context.Context, id int64, active bool) error
	DeleteMailbox(ctx context.Context, id int64) error

	ListAliases(ctx context.Context) ([]Alias, error)
	AliasByID(ctx context.Context, id int64) (Alias, error)
	CreateAlias(ctx context.Context, domainID int64, source, destination string) (int64, error)
	DeleteAlias(ctx context.Context, id int64) error

	// Webmail data, kept per mailbox address (the owner).
	MailPrefs(ctx context.Context, owner string) (MailPrefs, error)
	SetMailPrefs(ctx context.Context, owner string, p MailPrefs) error
	ListContacts(ctx context.Context, owner string) ([]Contact, error)
	CreateContact(ctx context.Context, owner, name, email string) (int64, error)
	UpdateContact(ctx context.Context, owner string, c Contact) error
	DeleteContact(ctx context.Context, owner string, id int64) error
	// DeleteMailData drops the prefs and contacts of a mailbox that is being deleted.
	DeleteMailData(ctx context.Context, owner string) error

	AddAudit(ctx context.Context, e AuditEntry) error
	// ListAudit returns the newest entries first; a non-empty target keeps only that target,
	// and entries whose action is in skip are left out.
	ListAudit(ctx context.Context, target string, limit int, skip ...string) ([]AuditEntry, error)

	Close() error
}
