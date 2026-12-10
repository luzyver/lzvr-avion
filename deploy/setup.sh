#!/bin/bash
# Embedded in avion; positional arguments are supplied by Setup.
set -Eeuo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
export LC_ALL=C
umask 077
mode=$1
binary=$2
unit=$3
account_script=$4
state=/var/lib/avion-setup
die() { echo "Setup: $*" >&2; exit 1; }
[[ $EUID == 0 ]] || die "run as root so setup can inspect all locations"
. /etc/os-release
case "$ID:${VERSION_ID:-}" in debian:12|ubuntu:24.04) supported=yes;; *) supported=no;; esac
printf 'System: %s; supported by the installer: %s\n' "$PRETTY_NAME" "$supported"

owned() { [[ -f $state/settings && $(stat -c '%u:%a' "$state") == 0:700 && ! -L $state ]]; }
command -v ss >/dev/null || die "iproute2 is required to check listening ports"
if [[ $mode == check ]]; then
    if owned; then
        if [[ -f $state/complete ]]; then echo 'Avion setup is complete.'
        elif [[ -f $state/rspamd-setup ]]; then echo 'Avion setup can be resumed.'
        else echo 'Found an unrecognized setup state in /var/lib/avion-setup. Resume it with the installer binary that created it.'; fi
    else
        found=$(conflicts)
        if [[ -n $found ]]; then printf 'A clean installation is blocked by:\n%s\n' "$found"; else echo 'No existing mail stack found.'; fi
    fi
    exit 0
fi
[[ $supported == yes && -d /run/systemd/system ]] || die "setup requires Debian 12 or Ubuntu 24.04 with systemd"
exec 9>/run/avion-setup.lock
flock -n 9 || die "another setup is already running"
if ! owned; then
    [[ ! -e $state && ! -L $state ]] || die "unrecognized setup state directory: $state"
    found=$(conflicts)
    [[ -z $found ]] || die "the server is not a clean VPS: $found"
    read -rp 'Email domain: ' domain
    valid_host "$domain" || die "invalid domain"
    read -rp "Mail hostname [mail.$domain]: " mail
    mail=${mail:-mail.$domain}
    valid_host "$mail" && [[ $mail != "$domain" ]] || die "the mail hostname must be valid and differ from the email domain"
    read -rp 'First admin mailbox name [admin]: ' admin
    admin=${admin:-admin}
    [[ $admin =~ ^[a-z][a-z0-9_-]{0,30}$ ]] || die "invalid admin mailbox name"
    [[ ${#admin}+${#domain}+1 -le 64 ]] || die "the admin address must be at most 64 characters"
    read -rp 'Public IPv4 address of the VPS for DNS: ' ipv4
    [[ $ipv4 =~ ^(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})$ ]] || die "invalid IPv4 address"
    for octet in "${BASH_REMATCH[@]:1}"; do (( octet < 256 )) || die "invalid IPv4 address"; done
    echo "Setup will install the mail services, database, and Avion, and configure mail TLS."
    read -rp 'Type INSTALL to continue: ' answer
    [[ $answer == INSTALL ]] || die "installation canceled"
    tmp=$(mktemp -d /var/lib/.avion-setup.XXXXXX)
    printf '%s\n' "$domain" "$mail" "$admin" "$ipv4" > "$tmp/settings"
    touch "$tmp/rspamd-setup"
    mv -T "$tmp" "$state"
fi
mapfile -t settings < "$state/settings"
if [[ -f $state/complete ]]; then echo 'Avion setup is complete.'; exit 0; fi
[[ -f $state/rspamd-setup ]] || die "unrecognized setup state in /var/lib/avion-setup. Resume it with the installer binary that created it."
domain=${settings[0]}; mail=${settings[1]}
# Read the admin and IPv4 from the end so state files with an extra web hostname field still load.
admin=${settings[-2]}; ipv4=${settings[-1]}
cd "$state"
# Install each generated configuration by rename, including secret-bearing files.
write_file() {
    local path=$1 owner=$2 group=$3 perm=$4 temp
    temp=$(mktemp "${path}.XXXXXX")
    cat > "$temp"
    chown "$owner:$group" "$temp"
    chmod "$perm" "$temp"
    mv -fT "$temp" "$path"
}
if [[ ! -f packages ]]; then
    # A persistent mask also prevents stock mail configurations starting after an interrupted run.
    for svc in postfix postfix@-.service dovecot rspamd; do systemctl mask "$svc"; done
    export DEBIAN_FRONTEND=noninteractive
    printf 'postfix postfix/mailname string %s\npostfix postfix/main_mailer_type select Internet Site\n' "$mail" | debconf-set-selections
    apt-get update
    apt-get install -y postfix postfix-mysql dovecot-imapd dovecot-mysql mariadb-server rspamd \
        openssl dnsutils curl python3-argon2 ca-certificates
    touch packages
fi
if ! getent passwd vmail >/dev/null; then useradd --system --user-group --home-dir /var/vmail --no-create-home --shell /usr/sbin/nologin vmail; fi
install -d -m 0750 -o vmail -g vmail /var/vmail
install -d -m 0750 -o root -g _rspamd /var/lib/rspamd/dkim
key=/var/lib/rspamd/dkim/$domain.mail.key
if [[ ! -f $key ]]; then
    openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 -out "$state/dkim.pending"
    write_file "$key" root _rspamd 0640 < "$state/dkim.pending"
    unlink "$state/dkim.pending"
fi
pub=$(openssl pkey -in "$key" -pubout -outform DER | base64 -w0)
cat <<DNS
Add these DNS records with proxying disabled.
$mail. A $ipv4
$domain. MX 10 $mail.
$domain. TXT "v=spf1 mx -all"
mail._domainkey.$domain. TXT v=DKIM1; k=rsa; p=$pub
_dmarc.$domain. TXT "v=DMARC1; p=none"
PTR $ipv4 -> $mail (at your VPS provider)
DNS
txt_record() { dig +short TXT "$1" | sed 's/" "//g;s/"//g'; }
if [[ $(dig +short A "$mail") != "$ipv4" ]] ||
   ! dig +short MX "$domain" | grep -Fxi "10 $mail." >/dev/null ||
   ! txt_record "mail._domainkey.$domain" | grep -F "p=$pub" >/dev/null ||
   ! txt_record "$domain" | grep -i '^v=spf1 ' >/dev/null ||
   ! txt_record "_dmarc.$domain" | grep -i '^v=DMARC1;' >/dev/null; then
    die "DNS is not ready. Run avion setup again after the records propagate."
fi
if ! dig +short -x "$ipv4" | grep -Fxi "$mail." >/dev/null; then
    echo "The PTR record does not match. Ask your VPS provider to point $ipv4 to $mail."
fi

# Accept operator-managed mail TLS, including a certificate supplied by an external proxy.
# A dedicated Certbot configuration keeps other renewal jobs and hooks out of this setup.
cert=/etc/avion-acme/live/$mail
if [[ -f mail-cert-dir ]]; then
    cert=$(<mail-cert-dir)
elif [[ -n ${AVION_SETUP_CERT_DIR:-} ]]; then
    cert=$AVION_SETUP_CERT_DIR
elif [[ -f tls && -r /etc/letsencrypt/live/$mail/fullchain.pem ]]; then
    cert=/etc/letsencrypt/live/$mail
fi
[[ $cert =~ ^/[a-zA-Z0-9._/-]+$ ]] || die "invalid certificate directory path"
if [[ $cert == /etc/avion-acme/live/"$mail" && ! -f $cert/fullchain.pem ]]; then
    [[ -z $(ss -Hltn 'sport = :80') ]] || die "port 80 is in use. Set AVION_SETUP_CERT_DIR to a directory containing fullchain.pem and privkey.pem, then resume setup."
    apt-get install -y --no-install-recommends certbot
    certbot certonly --standalone --config-dir /etc/avion-acme --work-dir /var/lib/avion-acme \
        --logs-dir /var/log/avion-acme --non-interactive --agree-tos --register-unsafely-without-email \
        --cert-name "$mail" -d "$mail" --keep-until-expiring
fi
[[ -r $cert/fullchain.pem && -r $cert/privkey.pem ]] || die "the mail certificate or private key is missing or unreadable in $cert"
openssl verify -purpose sslserver -verify_hostname "$mail" -untrusted "$cert/fullchain.pem" "$cert/fullchain.pem" >/dev/null || die "the mail certificate is not valid for $mail"
certpub=$(openssl x509 -in "$cert/fullchain.pem" -pubkey -noout)
keypub=$(openssl pkey -in "$cert/privkey.pem" -pubout)
[[ $certpub == "$keypub" ]] || die "the private key does not match the mail certificate"
write_file "$state/mail-cert-dir" root root 0600 <<< "$cert"
if [[ ! -f configured ]]; then
    systemctl enable --now mariadb
    for credential in panel-password lookup-password; do
        if [[ ! -f $credential ]]; then
            password=$(openssl rand -hex 32)
            [[ $password =~ ^[0-9a-f]{64}$ ]] || die "failed to generate a database password"
            write_file "$state/$credential" root root 0600 <<< "$password"
        fi
    done
    panel_pw=$(<panel-password); lookup_pw=$(<lookup-password)
    mariadb --no-defaults <<SQL
CREATE DATABASE IF NOT EXISTS mailserver;
CREATE DATABASE IF NOT EXISTS mailadmin;
USE mailserver;
CREATE TABLE IF NOT EXISTS virtual_domains (id INT AUTO_INCREMENT PRIMARY KEY, name VARCHAR(253) CHARACTER SET ascii NOT NULL UNIQUE) ENGINE=InnoDB;
CREATE TABLE IF NOT EXISTS virtual_users (id INT AUTO_INCREMENT PRIMARY KEY, domain_id INT NOT NULL, email VARCHAR(254) CHARACTER SET ascii NOT NULL UNIQUE, password VARCHAR(255) NOT NULL, FOREIGN KEY (domain_id) REFERENCES virtual_domains(id) ON DELETE CASCADE) ENGINE=InnoDB;
CREATE TABLE IF NOT EXISTS virtual_aliases (id INT AUTO_INCREMENT PRIMARY KEY, domain_id INT NOT NULL, source VARCHAR(254) CHARACTER SET ascii NOT NULL, destination VARCHAR(254) CHARACTER SET ascii NOT NULL, UNIQUE(source,destination), FOREIGN KEY (domain_id) REFERENCES virtual_domains(id) ON DELETE CASCADE) ENGINE=InnoDB;
INSERT IGNORE INTO virtual_domains(name) VALUES ('$domain');
CREATE USER IF NOT EXISTS 'avion'@'localhost' IDENTIFIED BY '$panel_pw';
CREATE USER IF NOT EXISTS 'avionlookup'@'localhost' IDENTIFIED BY '$lookup_pw';
GRANT SELECT,INSERT,UPDATE,DELETE ON mailserver.* TO 'avion'@'localhost';
GRANT ALTER ON mailserver.virtual_users TO 'avion'@'localhost';
GRANT ALL ON mailadmin.* TO 'avion'@'localhost';
GRANT SELECT ON mailserver.* TO 'avionlookup'@'localhost';
SQL
    install -d -m 0750 -o root -g vmail /etc/avion
    cat <<EOF | write_file /etc/avion/avion.env root vmail 0640
AVION_MAIL_DSN="avion:$panel_pw@unix(/run/mysqld/mysqld.sock)/mailserver?parseTime=true"
AVION_PANEL_DSN="avion:$panel_pw@unix(/run/mysqld/mysqld.sock)/mailadmin?parseTime=true"
AVION_MAIL_HOST=$mail
EOF
    set -a; . /etc/avion/avion.env; set +a
    if [[ ! "$binary" -ef /usr/local/bin/avion ]]; then
        install -m 0755 "$binary" /usr/local/bin/avion.setup-new
        mv -f /usr/local/bin/avion.setup-new /usr/local/bin/avion
    fi
    /usr/local/bin/avion migrate
    mariadb --no-defaults -e "REVOKE ALTER ON mailserver.virtual_users FROM 'avion'@'localhost'"
    sql_map() {
        cat <<EOF | write_file "/etc/postfix/avion-$1.cf" root postfix 0640
user = avionlookup
password = $lookup_pw
hosts = unix:/run/mysqld/mysqld.sock
dbname = mailserver
query = $2
EOF
    }
    sql_map domains "SELECT 1 FROM virtual_domains WHERE name='%s'"
    sql_map mailboxes "SELECT CONCAT(SUBSTRING_INDEX(email,'@',-1),'/',SUBSTRING_INDEX(email,'@',1),'/') FROM virtual_users WHERE email='%s' AND active=1"
    sql_map aliases "SELECT destination FROM virtual_aliases WHERE source='%s'"
    sql_map senders "SELECT email FROM virtual_users WHERE email='%s' AND active=1"
    postconf -e "myhostname=$mail" 'mydestination=localhost' 'inet_interfaces=all' \
        'mynetworks=127.0.0.0/8 [::1]/128' 'smtpd_relay_restrictions=permit_mynetworks,permit_sasl_authenticated,reject_unauth_destination' \
        'virtual_mailbox_domains=proxy:mysql:/etc/postfix/avion-domains.cf' 'virtual_mailbox_maps=proxy:mysql:/etc/postfix/avion-mailboxes.cf' \
        'virtual_alias_maps=proxy:mysql:/etc/postfix/avion-aliases.cf' 'virtual_mailbox_base=/var/vmail' \
        'smtpd_sender_login_maps=proxy:mysql:/etc/postfix/avion-senders.cf' \
        "virtual_uid_maps=static:$(id -u vmail)" "virtual_gid_maps=static:$(id -g vmail)" "virtual_minimum_uid=$(id -u vmail)" \
        "smtpd_tls_cert_file=$cert/fullchain.pem" "smtpd_tls_key_file=$cert/privkey.pem" 'smtpd_tls_security_level=may' \
        'smtp_tls_security_level=may' 'smtpd_sasl_type=dovecot' 'smtpd_sasl_path=private/auth' \
        'smtpd_milters=inet:127.0.0.1:11332' 'non_smtpd_milters=inet:127.0.0.1:11332' 'milter_default_action=tempfail' 'message_size_limit=20971520'
    postconf -M 'submission/inet=submission inet n - n - - smtpd'
    postconf -P 'submission/inet/smtpd_tls_security_level=encrypt' 'submission/inet/smtpd_sasl_auth_enable=yes' \
        'submission/inet/smtpd_sender_restrictions=reject_authenticated_sender_login_mismatch' \
        'submission/inet/smtpd_relay_restrictions=permit_sasl_authenticated,reject' 'submission/inet/milter_macro_daemon_name=ORIGINATING'
    cat <<EOF | write_file /etc/dovecot/dovecot.conf root root 0644
protocols = imap
ssl = required
ssl_cert = <$cert/fullchain.pem
ssl_key = <$cert/privkey.pem
auth_mechanisms = plain login
mail_location = maildir:/var/vmail/%d/%n
mail_uid = vmail
mail_gid = vmail
first_valid_uid = $(id -u vmail)
first_valid_gid = $(id -g vmail)
passdb {
 driver = sql
 args = /etc/dovecot/avion-sql.conf
}
userdb {
 driver = static
 args = uid=vmail gid=vmail home=/var/vmail/%d/%n
}
service auth {
 unix_listener /var/spool/postfix/private/auth {
  mode = 0660
  user = postfix
  group = postfix
 }
}
service imap-login {
 inet_listener imap {
  port = 0
 }
 inet_listener imaps {
  port = 993
  ssl = yes
 }
}
EOF
    cat <<EOF | write_file /etc/dovecot/avion-sql.conf root root 0600
driver = mysql
connect = host=/run/mysqld/mysqld.sock dbname=mailserver user=avionlookup password=$lookup_pw
default_pass_scheme = ARGON2ID
password_query = SELECT email AS user,password FROM virtual_users WHERE email='%u' AND active=1
EOF
    cat <<'EOF' | write_file /etc/rspamd/local.d/worker-proxy.inc root root 0644
bind_socket = "127.0.0.1:11332";
milter = yes;
EOF
    cat <<'EOF' | write_file /etc/rspamd/local.d/dkim_signing.conf root root 0644
selector = "mail";
path = "/var/lib/rspamd/dkim/$domain.$selector.key";
use_esld = false;
sign_authenticated = true;
sign_local = false;
EOF
    printf '%s\n' "$unit" | write_file /etc/systemd/system/avion.service root root 0644
    doveconf -n >/dev/null
    rspamadm configtest
    postfix check
    systemctl unmask postfix postfix@-.service dovecot rspamd
    systemctl daemon-reload
    systemctl enable rspamd dovecot postfix avion
    systemctl restart rspamd dovecot postfix avion
    if [[ $cert == /etc/avion-acme/live/"$mail" ]]; then
        cat <<'EOF' | write_file /etc/systemd/system/avion-mail-renew.service root root 0644
[Unit]
Description=Renew the Avion mail certificate
[Service]
Type=oneshot
ExecStart=/usr/bin/certbot renew --config-dir /etc/avion-acme --work-dir /var/lib/avion-acme --logs-dir /var/log/avion-acme --deploy-hook "/usr/bin/systemctl reload postfix dovecot"
EOF
        cat <<'EOF' | write_file /etc/systemd/system/avion-mail-renew.timer root root 0644
[Unit]
Description=Check the Avion mail certificate daily
[Timer]
OnCalendar=daily
RandomizedDelaySec=1h
Persistent=true
[Install]
WantedBy=timers.target
EOF
        systemctl daemon-reload
        systemctl enable --now avion-mail-renew.timer
    fi
    touch configured
fi
set -a; . /etc/avion/avion.env; set +a
python3 -c "$account_script" "$admin" "$domain" "$mail"
touch complete
echo "Avion is ready. Sign in at http://127.0.0.1:8971 as $admin@$domain"
