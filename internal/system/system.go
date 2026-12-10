// Package system is what Avion does on the mail server outside the database: measuring
// and deleting the Maildir of a mailbox.
package system

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Mail is the mail storage on disk.
type Mail interface {
	Exists(email string) (bool, error)
	// Usage returns bytes used per address. Addresses without a Maildir are absent.
	Usage(ctx context.Context) (map[string]int64, error)
	// Purge deletes the stored mail of one address. A missing Maildir is not an error.
	Purge(ctx context.Context, email string) error
}

var (
	addressRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9._+-]{0,62}[a-z0-9])?@[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?$`)
	domainRe  = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
)

// ValidDomain reports whether s is a lower-case host name with at least one dot.
func ValidDomain(s string) bool {
	return len(s) <= 253 && domainRe.MatchString(s)
}

// ValidAddress reports whether s is a lower-case address Avion is willing to manage.
// It is stricter than RFC 5321 on purpose: the address also becomes a directory name.
func ValidAddress(s string) bool {
	if !addressRe.MatchString(s) || strings.Contains(s, "..") {
		return false
	}
	return ValidDomain(s[strings.IndexByte(s, '@')+1:])
}

// Maildirs is the real storage: <Root>/<domain>/<local part>, as Dovecot's
// mail_location = maildir:/var/vmail/%d/%n lays it out. The process must run as the
// owner of those directories (vmail).
type Maildirs struct {
	Root string

	mu     sync.Mutex
	cached map[string]int64
	at     time.Time
}

// usageTTL keeps a page reload from walking every Maildir again.
const usageTTL = time.Minute

func (m *Maildirs) Usage(ctx context.Context) (map[string]int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cached != nil && time.Since(m.at) < usageTTL {
		return m.cached, nil
	}
	out := map[string]int64{}
	domains, err := os.ReadDir(m.Root)
	if err != nil {
		return nil, err
	}
	for _, d := range domains {
		if !d.IsDir() {
			continue
		}
		users, err := os.ReadDir(filepath.Join(m.Root, d.Name()))
		if err != nil {
			continue
		}
		for _, u := range users {
			if !u.IsDir() {
				continue
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			out[u.Name()+"@"+d.Name()] = dirSize(filepath.Join(m.Root, d.Name(), u.Name()))
		}
	}
	m.cached, m.at = out, time.Now()
	return out, nil
}

func dirSize(dir string) int64 {
	var n int64
	filepath.WalkDir(dir, func(_ string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return nil
		}
		if info, err := e.Info(); err == nil {
			n += info.Size()
		}
		return nil
	})
	return n
}

func (m *Maildirs) Purge(_ context.Context, email string) error {
	dir, err := m.dir(email)
	if err != nil {
		return err
	}
	if dir == "" {
		return nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	m.mu.Lock()
	m.cached = nil
	m.mu.Unlock()
	return nil
}

// dir resolves the Maildir of an address, refusing anything that is not a plain
// directory directly under <Root>/<domain>. It returns "" when there is none.
func (m *Maildirs) dir(email string) (string, error) {
	if !ValidAddress(email) {
		return "", fmt.Errorf("invalid email address: %q", email)
	}
	local, domain, _ := strings.Cut(email, "@")
	for _, p := range []string{filepath.Join(m.Root, domain), filepath.Join(m.Root, domain, local)} {
		info, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", fmt.Errorf("%s is not a regular directory", p)
		}
	}
	return filepath.Join(m.Root, domain, local), nil
}

func (m *Maildirs) Exists(email string) (bool, error) {
	if _, err := os.Stat(m.Root); err != nil {
		return false, err
	}
	dir, err := m.dir(email)
	return dir != "", err
}

// Demo is the storage of the demo mode: made-up sizes, nothing on disk.
type Demo struct {
	mu    sync.Mutex
	Sizes map[string]int64
}

func (d *Demo) Exists(email string) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.Sizes[email]
	return ok, nil
}

func (d *Demo) Usage(context.Context) (map[string]int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make(map[string]int64, len(d.Sizes))
	for k, v := range d.Sizes {
		out[k] = v
	}
	return out, nil
}

func (d *Demo) Purge(_ context.Context, email string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.Sizes, email)
	return nil
}
