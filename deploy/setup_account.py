"""Bootstrap one mailbox and exercise the local Avion API, SMTP and IMAP stack."""
from email.parser import HeaderParser
import getpass
import json
import os
import secrets
import subprocess
import sys
import tempfile
import time

from argon2.low_level import Type, hash_secret


def sql(statement):
    result = subprocess.run(
        ["mariadb", "--no-defaults", "--batch", "--skip-column-names"],
        input=statement, text=True, capture_output=True,
    )
    if result.returncode:
        # The database client may echo the statement, including a password hash.
        raise SystemExit("Failed to set up the mailbox in MariaDB.")
    return result.stdout.strip()


def main(local, domain, mail):
    address = f"{local}@{domain}"
    # Values are validated by setup.sh. Hex literals also keep data out of SQL syntax.
    user_sql = "0x" + address.encode().hex()
    domain_sql = "0x" + domain.encode().hex()
    password = getpass.getpass(f"Password for admin mailbox {address}: ")
    if not sql(f"SELECT id FROM mailserver.virtual_users WHERE email={user_sql}"):
        if not 10 <= len(password.encode()) <= 256 or password != getpass.getpass("Confirm password: "):
            raise SystemExit("The password must be 10–256 bytes long and match the confirmation.")
        hashed = b"{ARGON2ID}" + hash_secret(password.encode(), os.urandom(16), 3, 65536, 1, 32, Type.ID)
        sql(f"INSERT INTO mailserver.virtual_users(domain_id,email,password) "
            f"SELECT id,{user_sql},0x{hashed.hex()} FROM mailserver.virtual_domains WHERE name={domain_sql}")
    with tempfile.TemporaryDirectory() as temp:
        jar = os.path.join(temp, "cookies")
        def request(path, options=(), data=None, raw=False):
            result = subprocess.run([
                "curl", "--disable", "--fail", "--silent", "--show-error", "--max-time", "60",
                "--noproxy", "*",
                "-b", jar, "-c", jar, "-H", "X-Avion: 1",
                *options, f"http://127.0.0.1:8971/api/{path}"
            ], input=data, text=True, stdout=subprocess.PIPE, check=True)
            if raw:
                return result.stdout
            return json.loads(result.stdout) if result.stdout.strip() else None

        def login():
            return request("login", ["-H", "Content-Type: application/json", "--data-binary", "@-"],
                           json.dumps({"username": address, "password": password}))

        session = login()
        try:
            if session["mailbox"]["email"] != address:
                raise SystemExit("The signed-in mailbox does not match the expected address.")
            if not session.get("user"):
                subprocess.run(["/usr/local/bin/avion", "admin", "add", address], check=True)
                request("logout", ["-X", "POST"])
                session = login()
            if not session.get("user"):
                raise SystemExit("Admin login failed.")
            # Leave the delivered probe in the first admin's inbox.
            subject = "Avion installation test " + secrets.token_hex(6)
            request("mail/send", ["--form-string", "data=" + json.dumps({
                "to": address, "subject": subject, "text": f"This message verifies sending and receiving mail through {mail}."
            })])
            for _ in range(30):
                inbox = request("mail/messages?folder=INBOX")
                for message in inbox.get("messages") or []:
                    if message["subject"] != subject:
                        continue
                    uid = message["uid"]
                    source = request(f"mail/message/raw?folder=INBOX&uid={uid}", raw=True)
                    headers = HeaderParser().parsestr(source)
                    for signature in headers.get_all("DKIM-Signature", []):
                        tags = dict(part.strip().split("=", 1) for part in signature.split(";") if "=" in part)
                        if tags.get("d") == domain and tags.get("s") == "mail" and tags.get("b"):
                            print("Verified admin login, SMTP delivery, IMAP retrieval, and the test message's DKIM signature header.")
                            return
                    raise SystemExit("The test message arrived without the expected DKIM signature. Check the Rspamd logs.")
                time.sleep(2)
            raise SystemExit("The test message has not arrived. Check the Postfix queue and logs.")
        finally:
            request("logout", ["-X", "POST"])


if __name__ == "__main__":
    main(*sys.argv[1:])
