# Install Avion on a mail server

These instructions cover Postfix and Dovecot on Ubuntu or Debian. Enter passwords on the server and keep them out of the repository and your notes.

## Install on a clean VPS

Extract the release archive for your architecture and run the commands from the extracted directory. The binary embeds the installer and systemd unit. The installer fetches service packages through APT. The supported systems are Debian 12 and Ubuntu 24.04 with systemd.

```sh
sudo ./avion setup --check
```

This check inspects the OS version, configuration and data paths, service accounts, and listening ports. You can run it from a temporary directory on an existing mail server. Use check mode on production servers. A full installation test requires a clean VPS.

On a clean VPS, have a public IPv4 address, an email domain, a mail hostname, and access to your DNS and your VPS provider's PTR settings. Allow inbound TCP on ports 25, 587, and 993 and outbound TCP on port 25 at the provider. The Avion panel listens on loopback at `127.0.0.1:8971`. The operator manages the webmail domain and HTTPS reverse proxy.

```sh
sudo ./avion setup
```

1. Enter the email domain, mail hostname, first admin mailbox name, and public IPv4 address. Type `INSTALL` to confirm. The installer sets up Postfix, Dovecot, MariaDB, Rspamd, and Avion. Postfix passes messages to Rspamd through a local milter for spam filtering and DKIM signing of authenticated submissions. The installer keeps the new mail services stopped until their configuration is ready.
2. Add the displayed A, MX, SPF, DKIM, and DMARC records to DNS. Your VPS provider manages the PTR record. The installer uses the DKIM selector `mail`. Initial setup configures DKIM and the certificate for the first domain.
3. If DNS is still propagating, rerun the same command once the records are visible. The root-owned directory `/var/lib/avion-setup` stores the installation settings, database credentials, and completed steps. Keep this directory so setup can resume.
4. For SMTP and IMAP TLS, you can supply a trusted certificate. Run `sudo AVION_SETUP_CERT_DIR=/path/to/certificates ./avion setup` with a directory containing `fullchain.pem` and `privkey.pem` for the mail hostname. Update the certificate and reload Postfix and Dovecot when it renews. By default, the installer uses standalone Certbot for the mail hostname. This option requires port 80 to be free and reachable for HTTP-01 validation during issuance and renewal. The `avion-mail-renew.timer` timer handles automatic renewal. The installer creates the database schema, installs the binary at `/usr/local/bin/avion`, and enables the services. Enter the admin mailbox password in the terminal. If you repeat this step after the mailbox has been created, use the same password.
5. The installer signs in through the loopback API, sends a test message to the admin's own address over SMTP submission, and checks that it arrives over IMAP with a DKIM signature header for the expected domain and selector. Test outbound delivery to other email providers separately.

To upgrade a completed installation, follow [Update Avion](#update-avion). To connect Avion to an existing Postfix and Dovecot stack, follow the manual steps below.

## 1. Build

```sh
cd web && npm ci && npm run build && cd ..
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o avion ./cmd/avion
```

Copy `avion` to `/usr/local/bin/avion` with mode 755 and root ownership.

Each push to `master` publishes prebuilt `avion-linux-amd64.tar.gz` and `avion-linux-arm64.tar.gz` archives and their `.sha256` files to the `latest` release on GitHub. Each archive contains the `avion` binary, `avion.service`, `avion.env.example`, and this guide. Verify the archive with `sha256sum -c`, then continue from step 2 using the extracted files in place of the `deploy/...` paths.

## 2. Database

```sql
CREATE DATABASE mailadmin CHARACTER SET utf8mb4;
CREATE USER 'avion'@'127.0.0.1' IDENTIFIED BY '<db-password>';
GRANT SELECT, INSERT, UPDATE, DELETE ON mailserver.* TO 'avion'@'127.0.0.1';
GRANT ALL ON mailadmin.* TO 'avion'@'127.0.0.1';
-- Required to add active and avion_recovery during migration. You can revoke it afterward.
GRANT ALTER ON mailserver.virtual_users TO 'avion'@'127.0.0.1';
```

## 3. Configuration

```sh
install -d -m 750 -o root -g vmail /etc/avion
install -m 640 -o root -g vmail deploy/avion.env.example /etc/avion/avion.env
# Set the values in /etc/avion/avion.env.
```

`AVION_LISTEN` defaults to `127.0.0.1:8971`. If the reverse proxy runs on another machine, bind Avion to this server's private VPN or LAN address.

## 4. Migrate and create the first admin

As root, load the environment file before running the commands.

```sh
set -a; . /etc/avion/avion.env; set +a
avion migrate
avion admin add <name>
```

`migrate` creates the panel tables in `mailadmin`, including webmail settings and contacts. It adds `virtual_users.active` with a default of 1 so existing mailboxes stay active. `admin add` prompts for a password in the terminal.

To grant admin access to an existing mailbox, run `avion admin add user@example.com`. The owner signs in with their email address and mailbox password and can access both webmail and the admin panel. Anyone with the mailbox password can use that admin access. Admin access ends when the mailbox is disabled or deleted, and the owner must sign in again after a service restart.

## 5. Enforce mailbox deactivation

Back up the Dovecot and Postfix configuration files, then add `AND active = 1` to both queries.

- In Dovecot, update `password_query` in `/etc/dovecot/dovecot-sql.conf.ext` to use `... WHERE email = '%u' AND active = 1`.
- In Postfix, update the `virtual_mailbox_maps` query, typically in `/etc/postfix/mysql-virtual-mailbox-maps.cf`, to use `... WHERE email = '%s' AND active = 1`.

Run `systemctl reload dovecot postfix`. Until you make these changes, disabling a mailbox only updates its status in the panel.

## 6. Systemd service

```sh
install -m 644 deploy/avion.service /etc/systemd/system/avion.service
systemctl daemon-reload
systemctl enable --now avion
systemctl status avion
```

The service runs as `vmail`, which owns `/var/vmail` and can access it without sudo. If the status bar cannot check the queue, verify that `vmail` can run `postqueue -j` with the `postdrop` group and that `RestrictAddressFamilies` in `avion.service` includes `AF_NETLINK`. Postqueue needs that address family to enumerate network interfaces. Look for `getifaddrs` errors in `journalctl -u avion`.

## 7. External access

Put Avion behind a reverse proxy that terminates HTTPS with a valid certificate.

- Configure the proxy to forward requests for the panel hostname, such as `avion.example.com`, to the address in `AVION_LISTEN` and pass the `X-Forwarded-For` and `X-Forwarded-Proto` headers.
- If the proxy runs on a separate machine, allow access to port 8971 only from the proxy's address.
- Point the panel hostname's DNS record to the reverse proxy.

## 8. Webmail

With `AVION_WEBMAIL=on` (the default), the same sign-in page accepts an admin username or a full email address with its mailbox password. Mailbox owners can only see their own mail. The admin panel does not provide access to mailbox contents.

- Avion connects to Dovecot (`AVION_IMAP_ADDR`) and sends mail through Postfix submission (`AVION_SMTP_ADDR`) using the password entered by the mailbox owner. Certificates on both ports must be valid for `AVION_MAIL_HOST`.
- Avion keeps the mailbox password in memory for the duration of the session. Mailbox owners must sign in again after a restart. Admin-only sessions survive a restart.
- Each address can have up to five active sessions. Dovecot's per-user, per-IP connection limit (`mail_max_userip_connections`, default 10) also applies because all connections come from `127.0.0.1`.
- Avion creates the `Drafts`, `Sent`, `Junk`, and `Trash` folders on first sign-in if they are missing.
- Allow request bodies slightly larger than `AVION_MAX_MESSAGE_MB` in the reverse proxy (`client_max_body_size` in nginx). Set the Postfix `message_size_limit` at least that high.
- With webmail enabled, mailbox owners also use the sign-in page. Consider rate-limiting sign-in attempts at the reverse proxy.

Set `AVION_WEBMAIL=off` and restart Avion to restrict the panel to admins again.

## Update Avion

Replace the binary at `/usr/local/bin/avion`, run `avion migrate` if the schema has changed, then run `systemctl restart avion`.

## Mailbox activation and recovery

Run `avion migrate` before starting this version. The migration adds the nullable `avion_recovery` column to `virtual_users`. Existing mailbox passwords remain valid.

An admin creates an address or records a recovery request on the Mailbox page. The operator reviews the history and verifies the owner's identity through a separate, established channel. The operator then runs `avion recovery user@example.com` in a trusted terminal with the same database configuration and shares the code directly with the owner through that channel. Keep the code out of tickets and logs. The owner selects the mailbox activation or recovery option on the sign-in page and sets a password. The code expires after 15 minutes and can be used once. Issuing a new code invalidates the previous one.

To reassign an address with an existing Maildir, archive its old directory outside the mail root before registering the address again.
