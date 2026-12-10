package webmail

import (
	"bytes"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
)

// MemServer is an IMAP server that keeps its mail in memory. The demo mode and the
// tests run against it instead of Dovecot.
type MemServer struct {
	Addr string

	ln    net.Listener
	srv   *imapserver.Server
	mem   *imapmemserver.Server
	mu    sync.Mutex
	users map[string]*imapmemserver.User
}

func StartMemServer() (*MemServer, error) {
	return startMemServer(imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapIMAP4rev2: {}})
}

func startMemServer(caps imap.CapSet) (*MemServer, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	m := &MemServer{Addr: ln.Addr().String(), ln: ln, mem: imapmemserver.New(), users: map[string]*imapmemserver.User{}}
	m.srv = imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return m.mem.NewSession(), nil, nil
		},
		Caps:         caps,
		InsecureAuth: true,
	})
	go m.srv.Serve(ln)
	return m, nil
}

func (m *MemServer) Close() { m.srv.Close() }

// Config is how an Account reaches this server.
func (m *MemServer) Config() Config { return Config{Addr: m.Addr} }

// AddUser makes a mailbox with an empty inbox.
func (m *MemServer) AddUser(email, password string) error {
	u := imapmemserver.NewUser(email, password)
	if err := u.Create("INBOX", nil); err != nil {
		return err
	}
	m.mem.AddUser(u)
	m.mu.Lock()
	m.users[strings.ToLower(email)] = u
	m.mu.Unlock()
	return nil
}

type literal struct{ *bytes.Reader }

func (l literal) Size() int64 { return l.Reader.Size() }

// Put stores a message in a user's folder, making the folder when it is not there
// yet; it reports false for an unknown user.
func (m *MemServer) Put(email, folder string, raw []byte, at time.Time, flags ...imap.Flag) bool {
	m.mu.Lock()
	u := m.users[strings.ToLower(email)]
	m.mu.Unlock()
	if u == nil {
		return false
	}
	opts := &imap.AppendOptions{Flags: flags, Time: at}
	if _, err := u.Append(folder, literal{bytes.NewReader(raw)}, opts); err == nil {
		return true
	}
	if u.Create(folder, nil) != nil {
		return false
	}
	_, err := u.Append(folder, literal{bytes.NewReader(raw)}, opts)
	return err == nil
}

// Send delivers to the users of this server and drops the rest, so that the demo can
// send mail without reaching anyone.
func (m *MemServer) Send(_, _, _ string, to []string, raw []byte) error {
	for _, rcpt := range to {
		m.Put(rcpt, "INBOX", raw, time.Now())
	}
	return nil
}
