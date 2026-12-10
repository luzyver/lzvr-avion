package api

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/luzyver/lzvr-avion/internal/auth"
	"github.com/luzyver/lzvr-avion/internal/store"
	"github.com/luzyver/lzvr-avion/internal/system"
)

// ---- domains ----

func (s *Server) handleDomains(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListDomains(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"domains": list})
}

func (s *Server) handleDomainCreate(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name string }
	if !readJSON(w, r, &in) {
		return
	}
	name := strings.ToLower(strings.TrimSpace(in.Name))
	if !system.ValidDomain(name) {
		bad(w, "Invalid domain name. Use a name such as example.com.")
		return
	}
	id, err := s.Store.CreateDomain(r.Context(), name)
	if errors.Is(err, store.ErrExists) {
		writeErr(w, http.StatusConflict, "domain "+name+" already exists")
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.audit(r, "domain.create", name, "")
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

// A domain is only deleted empty: the tables cascade, so deleting a domain that still
// has mailboxes would silently delete every account in it.
func (s *Server) handleDomainDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	d, err := s.Store.DomainByID(r.Context(), id)
	if err != nil {
		fail(w, err)
		return
	}
	if d.Mailboxes > 0 || d.Aliases > 0 {
		writeErr(w, http.StatusConflict, fmt.Sprintf(
			"%s still has %d mailbox(es) and %d alias(es). Remove them before deleting the domain.", d.Name, d.Mailboxes, d.Aliases))
		return
	}
	if err := s.Store.DeleteDomain(r.Context(), id); err != nil {
		fail(w, err)
		return
	}
	s.audit(r, "domain.delete", d.Name, "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- mailboxes ----

type mailboxRow struct {
	store.Mailbox
	// Usage is bytes on disk; nil when it could not be measured.
	Usage *int64 `json:"usage"`
}

func (s *Server) handleMailboxes(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListMailboxes(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	usage, err := s.Mail.Usage(r.Context())
	if err != nil {
		log.Printf("mailbox usage: %v", err)
	}
	rows := make([]mailboxRow, 0, len(list))
	for _, b := range list {
		row := mailboxRow{Mailbox: b}
		if usage != nil {
			// No Maildir yet means no mail yet.
			n := usage[b.Email]
			row.Usage = &n
		}
		rows = append(rows, row)
	}
	writeJSON(w, http.StatusOK, map[string]any{"mailboxes": rows})
}

// managedAddress validates an address and finds the managed domain it belongs to.
// creating names what is being made ("a mailbox", "an alias") for the error message.
func (s *Server) managedAddress(w http.ResponseWriter, r *http.Request, raw, creating string) (string, store.Domain, bool) {
	email := strings.ToLower(strings.TrimSpace(raw))
	if !system.ValidAddress(email) {
		bad(w, "Invalid email address. Use lowercase letters, digits, periods, hyphens, plus signs, or underscores.")
		return "", store.Domain{}, false
	}
	_, domain, _ := strings.Cut(email, "@")
	d, err := s.Store.DomainByName(r.Context(), domain)
	if errors.Is(err, store.ErrNotFound) {
		bad(w, "Add "+domain+" on the Domains page before creating "+creating)
		return "", store.Domain{}, false
	}
	if err != nil {
		fail(w, err)
		return "", store.Domain{}, false
	}
	return email, d, true
}

func (s *Server) handleMailboxCreate(w http.ResponseWriter, r *http.Request) {
	var in struct{ Email string }
	if !readJSON(w, r, &in) {
		return
	}
	email, d, ok := s.managedAddress(w, r, in.Email, "a mailbox")
	if !ok {
		return
	}
	s.mailboxMu.Lock()
	defer s.mailboxMu.Unlock()
	exists, err := s.Mail.Exists(email)
	if err != nil {
		fail(w, err)
		return
	}
	if exists {
		writeErr(w, http.StatusConflict, "A Maildir already exists for this address. An operator must archive it before the address can be reused.")
		return
	}
	password, _, err := auth.NewToken()
	if err != nil {
		fail(w, err)
		return
	}
	hash, err := auth.HashMailPassword(password)
	if err != nil {
		fail(w, err)
		return
	}
	if _, err := s.Store.MailboxByEmail(r.Context(), email); err == nil {
		writeErr(w, http.StatusConflict, "mailbox "+email+" already exists")
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		fail(w, err)
		return
	}
	// An admin account left under this address (its mailbox was removed outside the
	// panel) must not pass to the new owner.
	if stale, err := s.revokeMailboxAdmin(r, email); err != nil {
		fail(w, err)
		return
	} else if stale {
		s.audit(r, "admin.delete", email, "Left over from the previous mailbox at this address")
	}
	id, err := s.Store.CreateMailbox(r.Context(), d.ID, email, hash)
	if errors.Is(err, store.ErrExists) {
		writeErr(w, http.StatusConflict, "mailbox "+email+" already exists")
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.audit(r, "mailbox.create", email, "")
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

// revokeMailboxAdmin deletes the admin account named after a mailbox address, if
// there is one, and tells whether there was.
func (s *Server) revokeMailboxAdmin(r *http.Request, email string) (bool, error) {
	a, err := s.Store.AdminByName(r.Context(), email)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := s.Store.DeleteAdmin(r.Context(), a.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		return false, err
	}
	return true, nil
}

func (s *Server) handleMailbox(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	b, err := s.Store.MailboxByID(r.Context(), id)
	if err != nil {
		fail(w, err)
		return
	}
	aliases, err := s.aliasesTo(r, b.Email)
	if err != nil {
		fail(w, err)
		return
	}
	// Sign-ins are left to the audit log: the history shows changes to the mailbox.
	history, err := s.Store.ListAudit(r.Context(), b.Email, 8, "login", "login.failed")
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mailbox": b, "aliases": aliases, "history": history})
}

// aliasesTo lists the aliases that deliver to email.
func (s *Server) aliasesTo(r *http.Request, email string) ([]store.Alias, error) {
	all, err := s.Store.ListAliases(r.Context())
	if err != nil {
		return nil, err
	}
	out := []store.Alias{}
	for _, a := range all {
		if a.Destination == email {
			out = append(out, a)
		}
	}
	return out, nil
}

func (s *Server) handleRecoveryRequest(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	b, err := s.Store.MailboxByID(r.Context(), id)
	if err != nil {
		fail(w, err)
		return
	}
	err = s.Store.AddAudit(r.Context(), store.AuditEntry{Actor: me(r).Username, Action: "mailbox.recovery", Target: b.Email, IP: clientIP(r)})
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

func (s *Server) handleMailboxActive(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in struct{ Active *bool }
	if !readJSON(w, r, &in) {
		return
	}
	if in.Active == nil {
		bad(w, "The active field is required")
		return
	}
	b, err := s.Store.MailboxByID(r.Context(), id)
	if err != nil {
		fail(w, err)
		return
	}
	if err := s.Store.SetMailboxActive(r.Context(), id, *in.Active); err != nil {
		fail(w, err)
		return
	}
	action := "mailbox.disable"
	if *in.Active {
		action = "mailbox.enable"
	} else {
		s.mail.drop(b.Email, "")
	}
	s.audit(r, action, b.Email, "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// Deleting a mailbox also deletes the alias rows that deliver to it (they would
// bounce), and, with ?purge=1, the stored mail.
func (s *Server) handleMailboxDelete(w http.ResponseWriter, r *http.Request) {
	s.mailboxMu.Lock()
	defer s.mailboxMu.Unlock()
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	purge, _ := strconv.ParseBool(r.URL.Query().Get("purge"))
	b, err := s.Store.MailboxByID(r.Context(), id)
	if err != nil {
		fail(w, err)
		return
	}
	aliases, err := s.aliasesTo(r, b.Email)
	if err != nil {
		fail(w, err)
		return
	}
	// The admin account of this mailbox goes first, and the mailbox stays when that
	// fails: whoever gets the address next must not inherit the panel.
	wasAdmin, err := s.revokeMailboxAdmin(r, b.Email)
	if err != nil {
		fail(w, err)
		return
	}
	if wasAdmin {
		s.audit(r, "admin.delete", b.Email, "Deleted with the mailbox")
	}
	if err := s.Store.DeleteMailbox(r.Context(), id); err != nil {
		fail(w, err)
		return
	}
	s.mail.drop(b.Email, "")
	if err := s.Store.DeleteMailData(r.Context(), b.Email); err != nil {
		log.Printf("delete settings and contacts for %s: %v", b.Email, err)
	}
	detail := "Mail contents retained"
	if purge {
		detail = "Mail contents deleted"
	}
	s.audit(r, "mailbox.delete", b.Email, detail)
	for _, a := range aliases {
		if err := s.Store.DeleteAlias(r.Context(), a.ID); err != nil {
			log.Printf("delete alias %s: %v", a.Source, err)
			continue
		}
		s.audit(r, "alias.delete", a.Source, "To "+a.Destination+" (deleted with the mailbox)")
	}
	if purge {
		if err := s.Mail.Purge(r.Context(), b.Email); err != nil {
			log.Printf("delete Maildir for %s: %v", b.Email, err)
			s.audit(r, "mailbox.delete", b.Email, "Failed to delete mail contents")
			writeErr(w, http.StatusInternalServerError,
				"Account "+b.Email+" was deleted, but its mail could not be removed from disk. See the Avion logs.")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "aliases": len(aliases)})
}

// ---- aliases ----

func (s *Server) handleAliases(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListAliases(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"aliases": list})
}

func (s *Server) handleAliasCreate(w http.ResponseWriter, r *http.Request) {
	var in struct{ Source, Destination string }
	if !readJSON(w, r, &in) {
		return
	}
	source, d, ok := s.managedAddress(w, r, in.Source, "an alias")
	if !ok {
		return
	}
	dest := strings.ToLower(strings.TrimSpace(in.Destination))
	if !system.ValidAddress(dest) {
		bad(w, "Invalid destination address")
		return
	}
	if dest == source {
		bad(w, "Destination address must differ from the alias address")
		return
	}
	id, err := s.Store.CreateAlias(r.Context(), d.ID, source, dest)
	if errors.Is(err, store.ErrExists) {
		writeErr(w, http.StatusConflict, source+" already forwards to "+dest)
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.audit(r, "alias.create", source, "To "+dest)
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

func (s *Server) handleAliasDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	a, err := s.Store.AliasByID(r.Context(), id)
	if err != nil {
		fail(w, err)
		return
	}
	if err := s.Store.DeleteAlias(r.Context(), id); err != nil {
		fail(w, err)
		return
	}
	s.audit(r, "alias.delete", a.Source, "To "+a.Destination)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- audit ----

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListAudit(r.Context(), "", 300)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": list})
}
