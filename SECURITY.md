# Security policy

Avion handles mailbox passwords and mail contents, so security reports get priority.

## Reporting a vulnerability

Please do not open a public issue. Report it privately through GitHub's
[private vulnerability reporting](https://github.com/luzyver/lzvr-avion/security/advisories/new).

Include the affected version (`avion version`), the steps to reproduce, and the impact you expect. You should get a first response within a few days. Once a fix is released, the advisory is published with credit to the reporter unless you prefer otherwise.

## Supported versions

Only the build published under the `latest` release receives fixes.

## Scope

Reports about Avion's own code, its installer, and the default configuration it writes are in scope. Weaknesses in Postfix, Dovecot, MariaDB, or Rspamd themselves belong with those projects.
