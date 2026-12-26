"""A mail provider for the scenarios: SMTP with STARTTLS, a sign-in and a certificate of its own authority."""

import base64
import functools
import pathlib
import socket
import ssl
import subprocess
import threading

NAME, PORT, USER, SECRET = "smtp.provider.test", 2587, "relay-user", "relay-Secret-77"
FOLDER = pathlib.Path("/root/fake-mail")
AUTHORITY = pathlib.Path("/usr/local/share/ca-certificates/fake-mail.crt")


def openssl(*args):
    subprocess.run(["openssl", *args], check=True, capture_output=True, cwd=FOLDER)


@functools.cache  # one for all scenarios, as there is one port
class Provider:
    def __init__(self):
        FOLDER.mkdir(exist_ok=True)
        openssl("req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "2", "-subj", "/CN=Fake authority", "-keyout", "ca.key", "-out", "ca.pem")
        self.certificate(NAME)
        self.trust(True)
        hosts = pathlib.Path("/etc/hosts")
        if NAME not in hosts.read_text():
            hosts.write_text(hosts.read_text() + f"127.0.0.1 {NAME}\n")
        self.tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        self.tls.load_cert_chain(FOLDER / "cert.pem", FOLDER / "key.pem")
        self.mails, self.clear, self.refuse, self.offer_tls = [], [], False, True
        self.listener = socket.create_server(("127.0.0.1", PORT))
        threading.Thread(target=self.accept, daemon=True).start()

    def certificate(self, name):
        """Writes cert.pem and key.pem, and returns both."""
        openssl("req", "-newkey", "rsa:2048", "-nodes", "-subj", f"/CN={name}", "-addext", f"subjectAltName=DNS:{name}", "-keyout", "key.pem", "-out", "req.pem")
        openssl("x509", "-req", "-in", "req.pem", "-CA", "ca.pem", "-CAkey", "ca.key", "-CAcreateserial", "-days", "2", "-copy_extensions", "copy", "-out", "cert.pem")
        return (FOLDER / "cert.pem").read_text(), (FOLDER / "key.pem").read_text()

    def trust(self, yes):
        if yes:
            AUTHORITY.write_text((FOLDER / "ca.pem").read_text())
        else:
            AUTHORITY.unlink()
        subprocess.run(["update-ca-certificates", *([] if yes else ["--fresh"])], check=True, capture_output=True)

    def accept(self):
        while True:
            connection, _ = self.listener.accept()
            threading.Thread(target=self.serve, args=(connection,), daemon=True).start()

    def serve(self, connection):
        try:
            self.talk(connection)
        except (OSError, ValueError):
            pass  # the other side hung up
        finally:
            connection.close()

    def talk(self, connection):
        lines, secure, mail = connection.makefile("rb"), False, None
        say = lambda text: connection.sendall(text.encode() + b"\r\n")
        say("220 fake")
        while line := lines.readline():
            text = line.decode().rstrip("\r\n")
            verb = text.split(" ")[0].upper()
            if not secure:
                self.clear.append(text)
            if verb == "EHLO":
                extra = "AUTH PLAIN LOGIN" if secure else "STARTTLS" if self.offer_tls else "SIZE"
                say("250-fake")
                say("250 " + extra)
            elif verb == "STARTTLS":
                say("220 go")
                connection = self.tls.wrap_socket(connection, server_side=True)
                lines, secure = connection.makefile("rb"), True
            elif verb == "AUTH":
                good = base64.b64decode(text.split(" ")[2]) == f"\0{USER}\0{SECRET}".encode()
                say("235 ok" if good and not self.refuse else "535 5.7.8 wrong, someone@secret.test")
            elif verb == "MAIL":
                mail = {"from": text[10:].split(">")[0].strip("<"), "to": []}
                say("250 ok")
            elif verb == "RCPT":
                mail["to"].append(text[8:].strip("<>"))
                say("250 ok")
            elif verb == "DATA":
                say("354 go")
                body = []
                while (part := lines.readline()) != b".\r\n":
                    if not part:
                        return
                    body.append(part[1:] if part.startswith(b"..") else part)
                self.mails.append(mail | {"data": b"".join(body).decode()})
                say("250 taken")
            elif verb == "QUIT":
                say("221 bye")
                return
            else:
                say("250 ok")
