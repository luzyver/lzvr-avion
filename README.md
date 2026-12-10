# Avion

[![ci](https://github.com/luzyver/lzvr-avion/actions/workflows/release.yml/badge.svg)](https://github.com/luzyver/lzvr-avion/actions/workflows/release.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-215643.svg)](LICENSE)

Avion is a web panel and webmail client for self-hosted Postfix and Dovecot mail servers. It ships as a single Go binary with the SvelteKit frontend embedded, so a server needs nothing beyond the binary, a systemd unit, and an environment file.

- **Administration.** Manage domains, mailboxes, aliases, forwarding, passwords, and recovery from the browser. Every change lands in an audit log. A status bar checks services, DNS (MX, SPF, DKIM, DMARC, PTR), certificates, and the mail queue.
- **Webmail.** Mailbox owners sign in with their own address and password. They can read, search, compose, reply, forward, and organize mail, with autosaved drafts, attachments, contacts, and bulk actions. HTML mail opens in a sandboxed frame with remote images blocked until the reader allows them.
- **Installer.** `avion setup` turns a clean Debian 12 or Ubuntu 24.04 VPS into a working mail server with Postfix, Dovecot, MariaDB, Rspamd, DKIM, and TLS, and then tests delivery end to end.

Administrators never get access to mailbox contents. Only the owner of a mailbox can read its mail.

## Try it locally

You need Go (see `go.mod` for the version) and Node.js 24 or later.

```sh
cd web && npm ci && npm run build && cd ..
go run ./cmd/avion -demo
```

Open http://127.0.0.1:8971. Demo mode uses in-memory sample data and never touches a database or mail server. Sign in as `admin` for the panel or as `admin@example.com` for webmail. Both use the password `avion-demo-123`.

To work on the frontend with hot reload, keep the demo server running and start Vite in another terminal:

```sh
cd web && npm run dev
```

## Install on a server

Each push to `master` publishes prebuilt Linux archives for `amd64` and `arm64` to the [`latest` release](https://github.com/luzyver/lzvr-avion/releases/tag/latest).

```sh
curl -LO https://github.com/luzyver/lzvr-avion/releases/download/latest/avion-linux-amd64.tar.gz
curl -LO https://github.com/luzyver/lzvr-avion/releases/download/latest/avion-linux-amd64.tar.gz.sha256
sha256sum -c avion-linux-amd64.tar.gz.sha256
tar -xzf avion-linux-amd64.tar.gz && cd avion-linux-amd64
sudo ./avion setup --check   # inspect the server without changing it
sudo ./avion setup           # install on a clean VPS
```

[`deploy/README.md`](deploy/README.md) covers the full installation, DNS records, connecting Avion to an existing Postfix and Dovecot stack, reverse proxy settings, and upgrades.

## Commands

| Command | Purpose |
| --- | --- |
| `avion` or `avion serve` | Run the panel and webmail |
| `avion setup [--check]` | Install a mail server on a clean VPS, or only check it |
| `avion migrate` | Create or update the panel database schema |
| `avion admin add <name\|email>` | Add an administrator, or grant admin access to a mailbox |
| `avion admin password <name>` | Change an administrator's password |
| `avion recovery <email>` | Issue an activation or recovery code for a mailbox |
| `avion version` | Print the build version |

Configuration comes from environment variables. See [`deploy/avion.env.example`](deploy/avion.env.example) for the full list.

## Project layout

```
cmd/avion/        entry point, CLI commands, and demo data
deploy/           installer, systemd unit, environment template, and install guide
internal/api/     HTTP API, sessions, and sign-in throttling
internal/auth/    password hashing in the Dovecot {ARGON2ID} format
internal/checks/  DNS, certificate, service, and queue checks
internal/store/   MariaDB and in-memory storage
internal/system/  Maildir and Postfix integration
internal/webmail/ IMAP and SMTP client for webmail
web/              SvelteKit frontend, embedded into the binary at build time
```

`PRODUCT.md` describes who Avion is for and what is planned. `DESIGN.md` documents the visual system.

## Development

```sh
cd web && npm ci && npm run check && npm run build && cd ..
go vet ./...
go test ./...
```

CI runs the same checks on every pull request. See [CONTRIBUTING.md](CONTRIBUTING.md) before opening one.

## Security

Please report vulnerabilities privately as described in [SECURITY.md](SECURITY.md).

## License

Avion is released under the [MIT License](LICENSE).
