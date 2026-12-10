# Product

<!-- impeccable:product-schema 1 -->

**Avion** takes its name from *Par Avion*, the marking on airmail envelopes.

## Platform

Web

## Stack

A single Go binary embeds a static SvelteKit frontend. Mail data lives in the MariaDB database `mailserver` that Postfix and Dovecot already use, in the `virtual_domains`, `virtual_users`, and `virtual_aliases` tables. The panel keeps its own data in a separate database, `mailadmin`.

## Users

Administrators of a small self-hosted mail server use the panel from a laptop to create a mailbox, request account recovery, add an alias, or investigate a mail problem. They visit infrequently and need to finish each task quickly.

Mailbox owners sign in with their email address and mailbox password to read and send mail daily from a laptop or phone.

## Product purpose

Avion gives administrators a web panel for their self-hosted Postfix and Dovecot mail server. They can manage mailboxes, aliases, and passwords without opening a terminal. The panel also surfaces DNS, certificate, and queue problems.

## Capabilities

Administration covers sign-in, administrator accounts (all super admins), domains, mailbox creation, recovery requests, deactivation, deletion, usage, aliases, forwarding, audit logs, and a status bar with service and DNS checks for the first domain.

Webmail lets mailbox owners sign in through the same page and access only their own mail. They can create, rename, delete, or empty folders, and search or page through messages. HTML messages open in a sandboxed frame that blocks remote images until the reader allows them. Readers can access attachments and download the original .eml file.

The composer supports formatting, attachments, replies, reply all, forwarding, and autosaved drafts. Mailbox owners can star messages, mark them as read, move them, mark them as spam, or delete them, one at a time or in bulk. Contacts provide address suggestions. Account settings cover the sender name, signature, and mailbox password.

## Roadmap

- Webmail: filters and automatic replies (Dovecot Sieve), conversation threads, keyboard shortcuts, HTML quoting in replies, and a calendar.
- Administration: domain administrator roles, per-domain DNS checks with a details page, the mail queue, the fail2ban blocklist, and TOTP.
- Later: quotas, per-domain DKIM keys, and tokens that applications can use to send mail.

## Constraints

- Avion must run comfortably on a small VPS (1 vCPU, 1 GB of RAM).
- The panel listens on loopback or a private network and is reached through an HTTPS reverse proxy. It never opens a new public port.
- Password hashes use the `{ARGON2ID}` format that Dovecot reads.
- The service runs as `vmail`, the Maildir owner, with `postdrop` as a supplementary group. It runs without sudo or a root helper so it can keep `NoNewPrivileges`.
- The project and its interface use English.
- Webmail keeps mailbox passwords in memory for the duration of the session. Restarting the service ends mailbox sessions.

## Decisions

- The visual direction is **Par Avion**. See `DESIGN.md` for details.
- All administrators are super admins for now. Separate domain administrators remain an open question.
- Only mailbox owners can read their own messages. Administrator access does not grant access to mailbox contents.
- Installation instructions are in `deploy/README.md`.
