// Package checks produces the status band: is each mail service up, is the certificate
// still good, is the queue moving, and does DNS say what a mail server needs.
package checks

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	OK      = "ok"
	Bad     = "bad"
	Unknown = "unknown"
)

type Check struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	State string `json:"state"`
	Text  string `json:"text"`
}

// Checker runs every check. domain is the mail domain whose DNS is looked at; it may
// be empty when no domain is managed yet.
type Checker interface {
	Run(ctx context.Context, domain string) []Check
}

// Live checks the machine it runs on.
type Live struct {
	MailHost string // mail.example.com
	TLSAddr  string // where to read the certificate from, e.g. 127.0.0.1:993
	Selector string // DKIM selector
}

// queueWarn is the queue length from which the band turns red.
const queueWarn = 50

func (l Live) Run(ctx context.Context, domain string) []Check {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	jobs := []func() Check{
		func() Check { return service(ctx, "postfix", "Postfix") },
		func() Check { return service(ctx, "dovecot", "Dovecot") },
		func() Check {
			// Existing mail stacks may sign with OpenDKIM instead of Rspamd.
			if _, err := os.Stat("/etc/rspamd"); errors.Is(err, os.ErrNotExist) {
				if _, err := os.Stat("/etc/opendkim.conf"); err == nil {
					return service(ctx, "opendkim", "OpenDKIM")
				}
			}
			return service(ctx, "rspamd", "Rspamd")
		},
		func() Check { return l.cert(ctx) },
		func() Check { return queue(ctx) },
		func() Check { return l.mx(ctx, domain) },
		func() Check { return txt(ctx, "spf", "SPF", domain, domain, "v=spf1") },
		func() Check { return txt(ctx, "dkim", "DKIM", domain, l.Selector+"._domainkey."+domain, "p=") },
		func() Check { return txt(ctx, "dmarc", "DMARC", domain, "_dmarc."+domain, "v=DMARC1") },
		func() Check { return l.ptr(ctx) },
	}
	out := make([]Check, len(jobs))
	var wg sync.WaitGroup
	for i, job := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = job()
		}()
	}
	wg.Wait()
	return out
}

func service(ctx context.Context, unit, label string) Check {
	c := Check{Key: unit, Label: label}
	out, err := exec.CommandContext(ctx, "systemctl", "is-active", unit).Output()
	state := strings.TrimSpace(string(out))
	switch {
	case state == "active":
		c.State, c.Text = OK, "Active"
	case state != "":
		// is-active exits non-zero for every state but active, and still prints it.
		c.State, c.Text = Bad, state
	default:
		c.State, c.Text = Unknown, unchecked(err)
	}
	return c
}

func (l Live) cert(ctx context.Context) Check {
	c := Check{Key: "cert", Label: "Certificate"}
	d := tls.Dialer{Config: &tls.Config{ServerName: l.MailHost}}
	conn, err := d.DialContext(ctx, "tcp", l.TLSAddr)
	if err != nil {
		var ce *tls.CertificateVerificationError
		if errors.As(err, &ce) {
			c.State, c.Text = Bad, "Invalid"
		} else {
			c.State, c.Text = Unknown, unchecked(err)
		}
		return c
	}
	defer conn.Close()
	days := int(time.Until(conn.(*tls.Conn).ConnectionState().PeerCertificates[0].NotAfter).Hours() / 24)
	c.State, c.Text = OK, fmt.Sprintf("%d days", days)
	if days < 14 {
		c.State = Bad
	}
	return c
}

func queue(ctx context.Context) Check {
	c := Check{Key: "queue", Label: "Queue"}
	out, err := exec.CommandContext(ctx, "postqueue", "-j").Output()
	if err != nil {
		c.State, c.Text = Unknown, unchecked(err)
		return c
	}
	// One JSON object per queued message, one per line.
	n := bytes.Count(out, []byte("\n"))
	c.State, c.Text = OK, fmt.Sprintf("%d queued", n)
	if n >= queueWarn {
		c.State = Bad
	}
	return c
}

func (l Live) mx(ctx context.Context, domain string) Check {
	c := Check{Key: "mx", Label: "MX"}
	if domain == "" {
		c.State, c.Text = Unknown, "No domain configured"
		return c
	}
	recs, err := net.DefaultResolver.LookupMX(ctx, domain)
	if len(recs) == 0 {
		return dnsFail(c, err)
	}
	for _, r := range recs {
		if strings.EqualFold(strings.TrimSuffix(r.Host, "."), l.MailHost) {
			c.State, c.Text = OK, "Matches"
			return c
		}
	}
	c.State, c.Text = Bad, "Points to another server"
	return c
}

// txt looks for a TXT record at name that contains marker.
func txt(ctx context.Context, key, label, domain, name, marker string) Check {
	c := Check{Key: key, Label: label}
	if domain == "" {
		c.State, c.Text = Unknown, "No domain configured"
		return c
	}
	recs, err := net.DefaultResolver.LookupTXT(ctx, name)
	for _, r := range recs {
		if strings.Contains(r, marker) {
			c.State, c.Text = OK, "Present"
			return c
		}
	}
	return dnsFail(c, err)
}

func (l Live) ptr(ctx context.Context) Check {
	c := Check{Key: "ptr", Label: "PTR"}
	ips, err := net.DefaultResolver.LookupHost(ctx, l.MailHost)
	if len(ips) == 0 {
		return dnsFail(c, err)
	}
	names, err := net.DefaultResolver.LookupAddr(ctx, ips[0])
	if len(names) == 0 {
		return dnsFail(c, err)
	}
	for _, n := range names {
		if strings.EqualFold(strings.TrimSuffix(n, "."), l.MailHost) {
			c.State, c.Text = OK, "Matches"
			return c
		}
	}
	c.State, c.Text = Bad, "Points to another hostname"
	return c
}

// dnsFail tells a missing record (a finding) from a lookup that did not work (no finding).
func dnsFail(c Check, err error) Check {
	var de *net.DNSError
	if err == nil || (errors.As(err, &de) && de.IsNotFound) {
		c.State, c.Text = Bad, "Missing"
	} else {
		c.State, c.Text = Unknown, unchecked(err)
	}
	return c
}

func unchecked(error) string { return "Could not check" }

// Static returns fixed results; the demo mode uses it.
type Static []Check

func (s Static) Run(context.Context, string) []Check { return s }
