package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
)

// MySQL talks to two databases on the mail server: mail (the tables Postfix and
// Dovecot read) and panel (Avion's own).
type MySQL struct {
	mail  *sql.DB
	panel *sql.DB
}

// OpenMySQL connects to both databases. The DSNs are go-sql-driver ones, for example
// avion:<password>@tcp(127.0.0.1:3306)/mailserver.
func OpenMySQL(ctx context.Context, mailDSN, panelDSN string) (*MySQL, error) {
	open := func(dsn string) (*sql.DB, error) {
		cfg, err := mysql.ParseDSN(dsn)
		if err != nil {
			return nil, err
		}
		cfg.ParseTime = true
		cfg.Loc = time.UTC
		if cfg.Params == nil {
			cfg.Params = map[string]string{}
		}
		cfg.Params["time_zone"] = "'+00:00'"
		db, err := sql.Open("mysql", cfg.FormatDSN())
		if err != nil {
			return nil, err
		}
		// The server has 961 MB of RAM and a handful of admins.
		db.SetMaxOpenConns(4)
		db.SetConnMaxLifetime(5 * time.Minute)
		if err := db.PingContext(ctx); err != nil {
			db.Close()
			return nil, err
		}
		return db, nil
	}
	mail, err := open(mailDSN)
	if err != nil {
		return nil, fmt.Errorf("mail database: %w", err)
	}
	panel, err := open(panelDSN)
	if err != nil {
		mail.Close()
		return nil, fmt.Errorf("panel database: %w", err)
	}
	return &MySQL{mail: mail, panel: panel}, nil
}

func (s *MySQL) Close() error { return errors.Join(s.mail.Close(), s.panel.Close()) }

const panelSchema = `
CREATE TABLE IF NOT EXISTS admins (
  id bigint NOT NULL AUTO_INCREMENT,
  username varchar(64) NOT NULL,
  password_hash varchar(255) NOT NULL,
  created_at datetime NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY username (username)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
CREATE TABLE IF NOT EXISTS sessions (
  token_hash char(64) NOT NULL,
  admin_id bigint NOT NULL,
  expires_at datetime NOT NULL,
  PRIMARY KEY (token_hash),
  KEY admin_id (admin_id),
  CONSTRAINT sessions_admin FOREIGN KEY (admin_id) REFERENCES admins (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
CREATE TABLE IF NOT EXISTS audit (
  id bigint NOT NULL AUTO_INCREMENT,
  at datetime NOT NULL,
  actor varchar(64) NOT NULL,
  action varchar(64) NOT NULL,
  target varchar(255) NOT NULL,
  detail varchar(500) NOT NULL DEFAULT '',
  ip varchar(64) NOT NULL DEFAULT '',
  PRIMARY KEY (id),
  KEY target (target)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
CREATE TABLE IF NOT EXISTS mail_prefs (
  owner varchar(255) NOT NULL,
  name varchar(100) NOT NULL DEFAULT '',
  signature text NOT NULL,
  remote_images tinyint(1) NOT NULL DEFAULT 0,
  PRIMARY KEY (owner)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
CREATE TABLE IF NOT EXISTS contacts (
  id bigint NOT NULL AUTO_INCREMENT,
  owner varchar(255) NOT NULL,
  name varchar(100) NOT NULL DEFAULT '',
  email varchar(255) NOT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY owner_email (owner, email)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`

// Migrate creates the panel tables and adds virtual_users.active to the mail database.
// It is safe to run again. The new column defaults to 1, so nothing changes for
// Postfix and Dovecot until their queries are told to look at it (see deploy/README.md).
func (s *MySQL) Migrate(ctx context.Context) ([]string, error) {
	var done []string
	for _, stmt := range strings.Split(panelSchema, ";") {
		if _, err := s.panel.ExecContext(ctx, stmt); err != nil {
			return done, fmt.Errorf("panel database: %w", err)
		}
	}
	done = append(done, "Panel tables (admins, sessions, audit, mail_prefs, contacts) are ready")
	ok, err := s.hasMailboxColumn(ctx, "active")
	if err != nil {
		return done, err
	}
	if !ok {
		if _, err := s.mail.ExecContext(ctx, "ALTER TABLE virtual_users ADD COLUMN active tinyint(1) NOT NULL DEFAULT 1"); err != nil {
			return done, fmt.Errorf("mail database: %w", err)
		}
	}
	ok, err = s.hasMailboxColumn(ctx, "avion_recovery")
	if err != nil {
		return done, err
	}
	if !ok {
		if _, err := s.mail.ExecContext(ctx, "ALTER TABLE virtual_users ADD COLUMN avion_recovery CHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL"); err != nil {
			return done, err
		}
	}
	return append(done, "The active and avion_recovery columns are ready"), nil
}

func (s *MySQL) MailboxSchemaReady(ctx context.Context) (bool, error) {
	for _, name := range []string{"active", "avion_recovery"} {
		ok, err := s.hasMailboxColumn(ctx, name)
		if err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}
func (s *MySQL) hasMailboxColumn(ctx context.Context, name string) (bool, error) {
	var n int
	err := s.mail.QueryRowContext(ctx, `SELECT COUNT(*) FROM information_schema.columns
		WHERE table_schema = DATABASE() AND table_name = 'virtual_users' AND column_name = ?`, name).Scan(&n)
	return n > 0, err
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// dup turns MySQL's duplicate-key error into ErrExists.
func dup(err error) error {
	var me *mysql.MySQLError
	if errors.As(err, &me) && me.Number == 1062 {
		return ErrExists
	}
	return err
}

// affected reports ErrNotFound when the statement matched no row.
func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- admins and sessions (panel database) ----

func (s *MySQL) CountAdmins(ctx context.Context) (int, error) {
	var n int
	err := s.panel.QueryRowContext(ctx, "SELECT COUNT(*) FROM admins").Scan(&n)
	return n, err
}

const adminCols = "id, username, password_hash, created_at"

func scanAdmin(row interface{ Scan(...any) error }) (Admin, error) {
	var a Admin
	err := row.Scan(&a.ID, &a.Username, &a.PasswordHash, &a.CreatedAt)
	return a, notFound(err)
}

func (s *MySQL) ListAdmins(ctx context.Context) ([]Admin, error) {
	rows, err := s.panel.QueryContext(ctx, "SELECT "+adminCols+" FROM admins ORDER BY username")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Admin{}
	for rows.Next() {
		a, err := scanAdmin(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *MySQL) AdminByID(ctx context.Context, id int64) (Admin, error) {
	return scanAdmin(s.panel.QueryRowContext(ctx, "SELECT "+adminCols+" FROM admins WHERE id = ?", id))
}

func (s *MySQL) AdminByName(ctx context.Context, name string) (Admin, error) {
	return scanAdmin(s.panel.QueryRowContext(ctx, "SELECT "+adminCols+" FROM admins WHERE username = ?", name))
}

func (s *MySQL) CreateAdmin(ctx context.Context, name, hash string) (int64, error) {
	res, err := s.panel.ExecContext(ctx, "INSERT INTO admins (username, password_hash) VALUES (?, ?)", name, hash)
	if err != nil {
		return 0, dup(err)
	}
	return res.LastInsertId()
}

func (s *MySQL) SetAdminPassword(ctx context.Context, id int64, hash string) error {
	_, err := s.panel.ExecContext(ctx, "UPDATE admins SET password_hash = ? WHERE id = ?", hash, id)
	return err
}

func (s *MySQL) DeleteAdmin(ctx context.Context, id int64) error {
	return affected(s.panel.ExecContext(ctx, "DELETE FROM admins WHERE id = ?", id))
}

func (s *MySQL) CreateSession(ctx context.Context, tokenHash string, adminID int64, expires time.Time) error {
	_, err := s.panel.ExecContext(ctx, "INSERT INTO sessions (token_hash, admin_id, expires_at) VALUES (?, ?, ?)",
		tokenHash, adminID, expires.UTC())
	return err
}

func (s *MySQL) SessionAdmin(ctx context.Context, tokenHash string) (Admin, error) {
	return scanAdmin(s.panel.QueryRowContext(ctx, `SELECT a.id, a.username, a.password_hash, a.created_at
		FROM sessions s JOIN admins a ON a.id = s.admin_id
		WHERE s.token_hash = ? AND s.expires_at > UTC_TIMESTAMP()`, tokenHash))
}

func (s *MySQL) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.panel.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", tokenHash)
	return err
}

func (s *MySQL) DeleteAdminSessions(ctx context.Context, adminID int64) error {
	_, err := s.panel.ExecContext(ctx, "DELETE FROM sessions WHERE admin_id = ?", adminID)
	return err
}

func (s *MySQL) PurgeSessions(ctx context.Context) error {
	_, err := s.panel.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at <= UTC_TIMESTAMP()")
	return err
}

// ---- domains, mailboxes, aliases (mail database) ----

const domainSelect = `SELECT d.id, d.name,
	(SELECT COUNT(*) FROM virtual_users u WHERE u.domain_id = d.id),
	(SELECT COUNT(*) FROM virtual_aliases a WHERE a.domain_id = d.id)
	FROM virtual_domains d`

func scanDomain(row interface{ Scan(...any) error }) (Domain, error) {
	var d Domain
	err := row.Scan(&d.ID, &d.Name, &d.Mailboxes, &d.Aliases)
	return d, notFound(err)
}

func (s *MySQL) ListDomains(ctx context.Context) ([]Domain, error) {
	rows, err := s.mail.QueryContext(ctx, domainSelect+" ORDER BY d.name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Domain{}
	for rows.Next() {
		d, err := scanDomain(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *MySQL) DomainByID(ctx context.Context, id int64) (Domain, error) {
	return scanDomain(s.mail.QueryRowContext(ctx, domainSelect+" WHERE d.id = ?", id))
}

func (s *MySQL) DomainByName(ctx context.Context, name string) (Domain, error) {
	return scanDomain(s.mail.QueryRowContext(ctx, domainSelect+" WHERE d.name = ?", name))
}

func (s *MySQL) CreateDomain(ctx context.Context, name string) (int64, error) {
	res, err := s.mail.ExecContext(ctx, "INSERT INTO virtual_domains (name) VALUES (?)", name)
	if err != nil {
		return 0, dup(err)
	}
	return res.LastInsertId()
}

func (s *MySQL) DeleteDomain(ctx context.Context, id int64) error {
	return affected(s.mail.ExecContext(ctx, "DELETE FROM virtual_domains WHERE id = ?", id))
}

func (s *MySQL) ListMailboxes(ctx context.Context) ([]Mailbox, error) {
	rows, err := s.mail.QueryContext(ctx, "SELECT id, domain_id, email, active FROM virtual_users ORDER BY email")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Mailbox{}
	for rows.Next() {
		var b Mailbox
		if err := rows.Scan(&b.ID, &b.DomainID, &b.Email, &b.Active); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *MySQL) MailboxByID(ctx context.Context, id int64) (Mailbox, error) {
	var b Mailbox
	err := s.mail.QueryRowContext(ctx, "SELECT id, domain_id, email, active FROM virtual_users WHERE id = ?", id).
		Scan(&b.ID, &b.DomainID, &b.Email, &b.Active)
	return b, notFound(err)
}

func (s *MySQL) CreateMailbox(ctx context.Context, domainID int64, email, hash string) (int64, error) {
	res, err := s.mail.ExecContext(ctx, "INSERT INTO virtual_users (domain_id, email, password) VALUES (?, ?, ?)", domainID, email, hash)
	if err != nil {
		return 0, dup(err)
	}
	return res.LastInsertId()
}

func (s *MySQL) IssueRecovery(ctx context.Context, email, digest string) error {
	return affected(s.mail.ExecContext(ctx, "UPDATE virtual_users SET avion_recovery=? WHERE email=? AND active=1", digest, email))
}
func (s *MySQL) RecoveryMailbox(ctx context.Context, email, digest string) (int64, error) {
	var id int64
	err := s.mail.QueryRowContext(ctx, "SELECT id FROM virtual_users WHERE email=? AND active=1 AND avion_recovery=?", email, digest).Scan(&id)
	return id, notFound(err)
}
func (s *MySQL) RedeemRecovery(ctx context.Context, id int64, digest, hash string) error {
	return affected(s.mail.ExecContext(ctx, "UPDATE virtual_users SET password=?, avion_recovery=NULL WHERE id=? AND active=1 AND avion_recovery=?", hash, id, digest))
}

func (s *MySQL) SetMailboxPassword(ctx context.Context, id int64, hash string) error {
	_, err := s.mail.ExecContext(ctx, "UPDATE virtual_users SET password = ?, avion_recovery=NULL WHERE id = ?", hash, id)
	return err
}

func (s *MySQL) SetMailboxActive(ctx context.Context, id int64, active bool) error {
	_, err := s.mail.ExecContext(ctx, "UPDATE virtual_users SET active = ? WHERE id = ?", active, id)
	return err
}

func (s *MySQL) DeleteMailbox(ctx context.Context, id int64) error {
	return affected(s.mail.ExecContext(ctx, "DELETE FROM virtual_users WHERE id = ?", id))
}

func (s *MySQL) ListAliases(ctx context.Context) ([]Alias, error) {
	rows, err := s.mail.QueryContext(ctx, "SELECT id, domain_id, source, destination FROM virtual_aliases ORDER BY source, destination")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Alias{}
	for rows.Next() {
		var a Alias
		if err := rows.Scan(&a.ID, &a.DomainID, &a.Source, &a.Destination); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *MySQL) AliasByID(ctx context.Context, id int64) (Alias, error) {
	var a Alias
	err := s.mail.QueryRowContext(ctx, "SELECT id, domain_id, source, destination FROM virtual_aliases WHERE id = ?", id).
		Scan(&a.ID, &a.DomainID, &a.Source, &a.Destination)
	return a, notFound(err)
}

// CreateAlias checks for the pair itself: the existing table has no unique key on it.
func (s *MySQL) CreateAlias(ctx context.Context, domainID int64, source, destination string) (int64, error) {
	var n int
	if err := s.mail.QueryRowContext(ctx, "SELECT COUNT(*) FROM virtual_aliases WHERE source = ? AND destination = ?",
		source, destination).Scan(&n); err != nil {
		return 0, err
	}
	if n > 0 {
		return 0, ErrExists
	}
	res, err := s.mail.ExecContext(ctx, "INSERT INTO virtual_aliases (domain_id, source, destination) VALUES (?, ?, ?)",
		domainID, source, destination)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *MySQL) DeleteAlias(ctx context.Context, id int64) error {
	return affected(s.mail.ExecContext(ctx, "DELETE FROM virtual_aliases WHERE id = ?", id))
}

// ---- audit (panel database) ----

func (s *MySQL) AddAudit(ctx context.Context, e AuditEntry) error {
	_, err := s.panel.ExecContext(ctx, "INSERT INTO audit (at, actor, action, target, detail, ip) VALUES (UTC_TIMESTAMP(), ?, ?, ?, ?, ?)",
		e.Actor, e.Action, e.Target, e.Detail, e.IP)
	return err
}

func (s *MySQL) ListAudit(ctx context.Context, target string, limit int, skip ...string) ([]AuditEntry, error) {
	q, args := "SELECT id, at, actor, action, target, detail, ip FROM audit", []any{}
	var where []string
	if target != "" {
		where = append(where, "target = ?")
		args = append(args, target)
	}
	if len(skip) > 0 {
		where = append(where, "action NOT IN (?"+strings.Repeat(", ?", len(skip)-1)+")")
		for _, a := range skip {
			args = append(args, a)
		}
	}
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	rows, err := s.panel.QueryContext(ctx, q+" ORDER BY id DESC LIMIT ?", append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.At, &e.Actor, &e.Action, &e.Target, &e.Detail, &e.IP); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *MySQL) MailboxByEmail(ctx context.Context, email string) (Mailbox, error) {
	var b Mailbox
	err := s.mail.QueryRowContext(ctx, "SELECT id, domain_id, email, active FROM virtual_users WHERE email = ?", email).
		Scan(&b.ID, &b.DomainID, &b.Email, &b.Active)
	if errors.Is(err, sql.ErrNoRows) {
		return Mailbox{}, ErrNotFound
	}
	return b, err
}

func (s *MySQL) MailPrefs(ctx context.Context, owner string) (MailPrefs, error) {
	var p MailPrefs
	err := s.panel.QueryRowContext(ctx, "SELECT name, signature, remote_images FROM mail_prefs WHERE owner = ?", owner).
		Scan(&p.Name, &p.Signature, &p.RemoteImages)
	if errors.Is(err, sql.ErrNoRows) {
		return MailPrefs{}, nil
	}
	return p, err
}

func (s *MySQL) SetMailPrefs(ctx context.Context, owner string, p MailPrefs) error {
	_, err := s.panel.ExecContext(ctx, `INSERT INTO mail_prefs (owner, name, signature, remote_images) VALUES (?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE name = VALUES(name), signature = VALUES(signature), remote_images = VALUES(remote_images)`,
		owner, p.Name, p.Signature, p.RemoteImages)
	return err
}

func (s *MySQL) ListContacts(ctx context.Context, owner string) ([]Contact, error) {
	rows, err := s.panel.QueryContext(ctx, "SELECT id, name, email FROM contacts WHERE owner = ? ORDER BY name, email", owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Contact{}
	for rows.Next() {
		var c Contact
		if err := rows.Scan(&c.ID, &c.Name, &c.Email); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *MySQL) CreateContact(ctx context.Context, owner, name, email string) (int64, error) {
	res, err := s.panel.ExecContext(ctx, "INSERT INTO contacts (owner, name, email) VALUES (?, ?, ?)", owner, name, email)
	if err != nil {
		return 0, dup(err)
	}
	return res.LastInsertId()
}

func (s *MySQL) UpdateContact(ctx context.Context, owner string, c Contact) error {
	// Not affected(): saving a contact without changing it updates no row.
	var n int
	if err := s.panel.QueryRowContext(ctx, "SELECT COUNT(*) FROM contacts WHERE id = ? AND owner = ?", c.ID, owner).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	_, err := s.panel.ExecContext(ctx, "UPDATE contacts SET name = ?, email = ? WHERE id = ? AND owner = ?", c.Name, c.Email, c.ID, owner)
	return dup(err)
}

func (s *MySQL) DeleteContact(ctx context.Context, owner string, id int64) error {
	return affected(s.panel.ExecContext(ctx, "DELETE FROM contacts WHERE id = ? AND owner = ?", id, owner))
}

func (s *MySQL) DeleteMailData(ctx context.Context, owner string) error {
	if _, err := s.panel.ExecContext(ctx, "DELETE FROM mail_prefs WHERE owner = ?", owner); err != nil {
		return err
	}
	_, err := s.panel.ExecContext(ctx, "DELETE FROM contacts WHERE owner = ?", owner)
	return err
}
