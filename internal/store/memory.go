package store

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"
)

// Memory keeps everything in process memory.
type Memory struct {
	mu        sync.Mutex
	next      int64
	admins    []Admin
	sessions  map[string]memSession
	domains   []Domain
	mailboxes []Mailbox
	recovery  map[int64]string
	hashes    map[int64]string // mailbox id -> password hash
	aliases   []Alias
	audit     []AuditEntry
	prefs     map[string]MailPrefs
	contacts  map[string][]Contact
}

type memSession struct {
	adminID int64
	expires time.Time
}

func NewMemory() *Memory {
	return &Memory{
		recovery: map[int64]string{}, sessions: map[string]memSession{}, hashes: map[int64]string{},
		prefs: map[string]MailPrefs{}, contacts: map[string][]Contact{},
	}
}

func (m *Memory) id() int64 { m.next++; return m.next }

func (m *Memory) Close() error { return nil }

func (m *Memory) CountAdmins(context.Context) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.admins), nil
}

func (m *Memory) ListAdmins(context.Context) ([]Admin, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := slices.Clone(m.admins)
	slices.SortFunc(out, func(a, b Admin) int { return strings.Compare(a.Username, b.Username) })
	return out, nil
}

func (m *Memory) AdminByID(_ context.Context, id int64) (Admin, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.admins {
		if a.ID == id {
			return a, nil
		}
	}
	return Admin{}, ErrNotFound
}

func (m *Memory) AdminByName(_ context.Context, name string) (Admin, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.admins {
		if a.Username == name {
			return a, nil
		}
	}
	return Admin{}, ErrNotFound
}

func (m *Memory) CreateAdmin(_ context.Context, name, hash string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.admins {
		if a.Username == name {
			return 0, ErrExists
		}
	}
	a := Admin{ID: m.id(), Username: name, PasswordHash: hash, CreatedAt: time.Now()}
	m.admins = append(m.admins, a)
	return a.ID, nil
}

func (m *Memory) SetAdminPassword(_ context.Context, id int64, hash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.admins {
		if m.admins[i].ID == id {
			m.admins[i].PasswordHash = hash
			return nil
		}
	}
	return ErrNotFound
}

func (m *Memory) DeleteAdmin(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := len(m.admins)
	m.admins = slices.DeleteFunc(m.admins, func(a Admin) bool { return a.ID == id })
	if len(m.admins) == n {
		return ErrNotFound
	}
	for k, s := range m.sessions {
		if s.adminID == id {
			delete(m.sessions, k)
		}
	}
	return nil
}

func (m *Memory) CreateSession(_ context.Context, tokenHash string, adminID int64, expires time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[tokenHash] = memSession{adminID, expires}
	return nil
}

func (m *Memory) SessionAdmin(ctx context.Context, tokenHash string) (Admin, error) {
	m.mu.Lock()
	s, ok := m.sessions[tokenHash]
	m.mu.Unlock()
	if !ok || time.Now().After(s.expires) {
		return Admin{}, ErrNotFound
	}
	return m.AdminByID(ctx, s.adminID)
}

func (m *Memory) DeleteSession(_ context.Context, tokenHash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, tokenHash)
	return nil
}

func (m *Memory) DeleteAdminSessions(_ context.Context, adminID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, s := range m.sessions {
		if s.adminID == adminID {
			delete(m.sessions, k)
		}
	}
	return nil
}

func (m *Memory) PurgeSessions(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, s := range m.sessions {
		if time.Now().After(s.expires) {
			delete(m.sessions, k)
		}
	}
	return nil
}

func (m *Memory) counted(d Domain) Domain {
	d.Mailboxes, d.Aliases = 0, 0
	for _, b := range m.mailboxes {
		if b.DomainID == d.ID {
			d.Mailboxes++
		}
	}
	for _, a := range m.aliases {
		if a.DomainID == d.ID {
			d.Aliases++
		}
	}
	return d
}

func (m *Memory) ListDomains(context.Context) ([]Domain, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Domain, 0, len(m.domains))
	for _, d := range m.domains {
		out = append(out, m.counted(d))
	}
	slices.SortFunc(out, func(a, b Domain) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

func (m *Memory) DomainByID(_ context.Context, id int64) (Domain, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.domains {
		if d.ID == id {
			return m.counted(d), nil
		}
	}
	return Domain{}, ErrNotFound
}

func (m *Memory) DomainByName(_ context.Context, name string) (Domain, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.domains {
		if d.Name == name {
			return m.counted(d), nil
		}
	}
	return Domain{}, ErrNotFound
}

func (m *Memory) CreateDomain(_ context.Context, name string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.domains {
		if d.Name == name {
			return 0, ErrExists
		}
	}
	d := Domain{ID: m.id(), Name: name}
	m.domains = append(m.domains, d)
	return d.ID, nil
}

func (m *Memory) DeleteDomain(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := len(m.domains)
	m.domains = slices.DeleteFunc(m.domains, func(d Domain) bool { return d.ID == id })
	if len(m.domains) == n {
		return ErrNotFound
	}
	// The real tables cascade.
	m.mailboxes = slices.DeleteFunc(m.mailboxes, func(b Mailbox) bool { return b.DomainID == id })
	m.aliases = slices.DeleteFunc(m.aliases, func(a Alias) bool { return a.DomainID == id })
	return nil
}

func (m *Memory) ListMailboxes(context.Context) ([]Mailbox, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := slices.Clone(m.mailboxes)
	slices.SortFunc(out, func(a, b Mailbox) int { return strings.Compare(a.Email, b.Email) })
	return out, nil
}

func (m *Memory) MailboxByID(_ context.Context, id int64) (Mailbox, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, b := range m.mailboxes {
		if b.ID == id {
			return b, nil
		}
	}
	return Mailbox{}, ErrNotFound
}

func (m *Memory) CreateMailbox(_ context.Context, domainID int64, email, hash string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, b := range m.mailboxes {
		if b.Email == email {
			return 0, ErrExists
		}
	}
	b := Mailbox{ID: m.id(), DomainID: domainID, Email: email, Active: true}
	m.mailboxes = append(m.mailboxes, b)
	m.hashes[b.ID] = hash
	return b.ID, nil
}

func (m *Memory) SetMailboxPassword(_ context.Context, id int64, hash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.hashes[id]; !ok {
		return ErrNotFound
	}
	delete(m.recovery, id)
	m.hashes[id] = hash
	return nil
}

func (m *Memory) IssueRecovery(ctx context.Context, email, digest string) error {
	b, err := m.MailboxByEmail(ctx, email)
	if err != nil {
		return err
	}
	if !b.Active {
		return ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.recovery[b.ID] = digest
	return nil
}
func (m *Memory) RecoveryMailbox(ctx context.Context, email, digest string) (int64, error) {
	b, err := m.MailboxByEmail(ctx, email)
	if err != nil {
		return 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !b.Active || m.recovery[b.ID] != digest {
		return 0, ErrNotFound
	}
	return b.ID, nil
}
func (m *Memory) RedeemRecovery(_ context.Context, id int64, digest, hash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, b := range m.mailboxes {
		if b.ID == id && b.Active && m.recovery[id] == digest {
			delete(m.recovery, id)
			m.hashes[id] = hash
			return nil
		}
	}
	return ErrNotFound
}

// MailboxHash is for tests: the stored password hash of a mailbox.
func (m *Memory) MailboxHash(id int64) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hashes[id]
}

func (m *Memory) SetMailboxActive(_ context.Context, id int64, active bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.mailboxes {
		if m.mailboxes[i].ID == id {
			m.mailboxes[i].Active = active
			return nil
		}
	}
	return ErrNotFound
}

func (m *Memory) DeleteMailbox(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := len(m.mailboxes)
	m.mailboxes = slices.DeleteFunc(m.mailboxes, func(b Mailbox) bool { return b.ID == id })
	if len(m.mailboxes) == n {
		return ErrNotFound
	}
	delete(m.hashes, id)
	return nil
}

func (m *Memory) ListAliases(context.Context) ([]Alias, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := slices.Clone(m.aliases)
	slices.SortFunc(out, func(a, b Alias) int {
		if c := strings.Compare(a.Source, b.Source); c != 0 {
			return c
		}
		return strings.Compare(a.Destination, b.Destination)
	})
	return out, nil
}

func (m *Memory) AliasByID(_ context.Context, id int64) (Alias, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.aliases {
		if a.ID == id {
			return a, nil
		}
	}
	return Alias{}, ErrNotFound
}

func (m *Memory) CreateAlias(_ context.Context, domainID int64, source, destination string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.aliases {
		if a.Source == source && a.Destination == destination {
			return 0, ErrExists
		}
	}
	a := Alias{ID: m.id(), DomainID: domainID, Source: source, Destination: destination}
	m.aliases = append(m.aliases, a)
	return a.ID, nil
}

func (m *Memory) DeleteAlias(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := len(m.aliases)
	m.aliases = slices.DeleteFunc(m.aliases, func(a Alias) bool { return a.ID == id })
	if len(m.aliases) == n {
		return ErrNotFound
	}
	return nil
}

func (m *Memory) AddAudit(_ context.Context, e AuditEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e.ID = m.id()
	if e.At.IsZero() {
		e.At = time.Now()
	}
	m.audit = append(m.audit, e)
	return nil
}

func (m *Memory) ListAudit(_ context.Context, target string, limit int, skip ...string) ([]AuditEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []AuditEntry{}
	for i := len(m.audit) - 1; i >= 0 && len(out) < limit; i-- {
		if (target == "" || m.audit[i].Target == target) && !slices.Contains(skip, m.audit[i].Action) {
			out = append(out, m.audit[i])
		}
	}
	return out, nil
}

func (m *Memory) MailboxByEmail(_ context.Context, email string) (Mailbox, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, b := range m.mailboxes {
		if b.Email == email {
			return b, nil
		}
	}
	return Mailbox{}, ErrNotFound
}

func (m *Memory) MailPrefs(_ context.Context, owner string) (MailPrefs, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.prefs[owner], nil
}

func (m *Memory) SetMailPrefs(_ context.Context, owner string, p MailPrefs) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prefs[owner] = p
	return nil
}

func (m *Memory) ListContacts(_ context.Context, owner string) ([]Contact, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := slices.Clone(m.contacts[owner])
	if out == nil {
		out = []Contact{}
	}
	slices.SortFunc(out, func(a, b Contact) int {
		return strings.Compare(strings.ToLower(a.Name+" "+a.Email), strings.ToLower(b.Name+" "+b.Email))
	})
	return out, nil
}

func (m *Memory) CreateContact(_ context.Context, owner, name, email string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.contacts[owner] {
		if c.Email == email {
			return 0, ErrExists
		}
	}
	id := m.id()
	m.contacts[owner] = append(m.contacts[owner], Contact{ID: id, Name: name, Email: email})
	return id, nil
}

func (m *Memory) UpdateContact(_ context.Context, owner string, c Contact) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	at := -1
	for i, have := range m.contacts[owner] {
		if have.ID == c.ID {
			at = i
		} else if have.Email == c.Email {
			return ErrExists
		}
	}
	if at < 0 {
		return ErrNotFound
	}
	m.contacts[owner][at] = c
	return nil
}

func (m *Memory) DeleteContact(_ context.Context, owner string, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, c := range m.contacts[owner] {
		if c.ID == id {
			m.contacts[owner] = slices.Delete(m.contacts[owner], i, i+1)
			return nil
		}
	}
	return ErrNotFound
}

func (m *Memory) DeleteMailData(_ context.Context, owner string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.prefs, owner)
	delete(m.contacts, owner)
	return nil
}
