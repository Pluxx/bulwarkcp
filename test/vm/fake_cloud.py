"""Google and Microsoft as far as rclone and the panel need them, for the test VM. Standard library only."""

import hashlib
import http.server
import json
import re
import ssl
import subprocess
import threading
import time
import urllib.parse

ADDRESS, PORT = "10.99.8.9", 9443  # not on loopback, which the panel refuses for backups
S3 = "s3.fake.test"  # "rclone serve s3" answers there, with the same certificate
HOSTS = ["oauth2.googleapis.com", "www.googleapis.com", "login.microsoftonline.com", "graph.microsoft.com"]
FOLDER = "application/vnd.google-apps.folder"


class Drive:
    """The files of one account, by ID."""

    def __init__(self):
        self.items = {"root": {"id": "root", "name": "root", "parent": "", "folder": True, "data": b""}}
        self.count = 0

    def add(self, parent, name, folder=False, data=b""):
        self.count += 1
        item = {"id": f"id{self.count}", "name": name, "parent": parent, "folder": folder, "data": data}
        self.items[item["id"]] = item
        return item

    def children(self, parent):
        return [i for i in self.items.values() if i["parent"] == parent]

    def child(self, parent, name):
        return next((i for i in self.children(parent) if i["name"].lower() == name.lower()), None)

    def find(self, path, start="root"):
        item = self.items.get(start)
        for name in filter(None, path.split("/")):
            item = item and self.child(item["id"], name)
        return item

    def delete(self, item):
        for child in self.children(item["id"]):
            self.delete(child)
        self.items.pop(item["id"], None)

    def paths(self):
        def path(item):
            return "" if item["id"] == "root" else path(self.items[item["parent"]]) + "/" + item["name"]

        return {path(i): i["data"] for i in self.items.values() if not i["folder"]}


class FakeCloud:
    def __init__(self):
        self.drives = {"google": Drive(), "microsoft": Drive()}
        self.account = "0123456789"
        self.signed_out = False
        self.tokens = 0
        self.access = set()
        self.refresh = set()
        self.problems = []
        self.uploads = {}

    def start(self):
        """Takes over the names of the real servers on this VM."""
        folder = "/root/fake-cloud"
        subprocess.run(["mkdir", "-p", folder], check=True)
        names = ",".join("DNS:" + h for h in [*HOSTS, S3])
        subprocess.run(["openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-nodes", "-days", "2", "-subj", "/CN=BulwarkCP test",
                        "-addext", "subjectAltName=" + names, "-keyout", folder + "/key.pem", "-out", "/usr/local/share/ca-certificates/fake-cloud.crt"], check=True, capture_output=True)
        subprocess.run(["update-ca-certificates"], check=True, capture_output=True)
        subprocess.run(["ip", "address", "replace", ADDRESS + "/32", "dev", "lo"], check=True)
        with open("/etc/hosts", "a") as hosts:
            hosts.write("".join(f"{ADDRESS} {h}\n" for h in [*HOSTS, S3]))
        subprocess.run(["nft", "-f", "-"], input=f"table ip fakecloud {{\nchain out {{\ntype nat hook output priority -100;\nip daddr {ADDRESS} tcp dport 443 dnat to {ADDRESS}:{PORT}\n}}\n}}\n", text=True, check=True)
        context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        context.load_cert_chain("/usr/local/share/ca-certificates/fake-cloud.crt", folder + "/key.pem")

        class Handler(Requests):
            cloud = self

        server = http.server.ThreadingHTTPServer((ADDRESS, PORT), Handler)
        server.socket = context.wrap_socket(server.socket, server_side=True, do_handshake_on_connect=False)
        server.daemon_threads = True
        threading.Thread(target=server.serve_forever, daemon=True).start()

    def stop(self):
        subprocess.run(["nft", "delete", "table", "ip", "fakecloud"], check=True)
        subprocess.run(["ip", "address", "delete", ADDRESS + "/32", "dev", "lo"], check=True)
        subprocess.run(["sed", "-i", f"/^{ADDRESS} /d", "/etc/hosts"], check=True)
        subprocess.run("rm -f /usr/local/share/ca-certificates/fake-cloud.crt && update-ca-certificates --fresh", shell=True, check=True, capture_output=True)

    def new_token(self):
        self.tokens += 1
        access, refresh = f"access-{self.tokens}", f"refresh-{self.tokens}"
        self.access.add(access)
        self.refresh.add(refresh)
        return {"access_token": access, "refresh_token": refresh, "token_type": "Bearer", "expires_in": 5}  # so each start of rclone renews it


class Requests(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    timeout = 60

    def log_message(self, *_):
        pass

    def body(self):
        if self.headers.get("Transfer-Encoding", "").lower() != "chunked":
            return self.rfile.read(int(self.headers.get("Content-Length") or 0))
        data = b""
        while size := int(self.rfile.readline().split(b";")[0], 16):
            data += self.rfile.read(size)
            self.rfile.readline()
        self.rfile.readline()
        return data

    def reply(self, status, value=None, **headers):
        raw = value if isinstance(value, bytes) else b"" if value is None else json.dumps(value).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json" if not isinstance(value, bytes) else "application/octet-stream")
        self.send_header("Content-Length", str(len(raw)))
        for name, text in headers.items():
            self.send_header(name.replace("_", "-"), text)
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(raw)

    def content(self, data):
        span = re.match(r"bytes=(\d+)-(\d*)", self.headers.get("Range", ""))
        if not span:
            return self.reply(200, data)
        start, end = int(span[1]), int(span[2] or len(data) - 1)
        return self.reply(206, data[start:end + 1], Content_Range=f"bytes {start}-{min(end, len(data) - 1)}/{len(data)}")

    def handle_one(self):
        host = self.headers.get("Host", "")
        url = urllib.parse.urlsplit(self.path)
        path, query = urllib.parse.unquote(url.path), {k: v[0] for k, v in urllib.parse.parse_qs(url.query).items()}
        body = self.body()
        if path.endswith("/token"):
            return self.token(host, dict(urllib.parse.parse_qsl(body.decode())))
        if not path.startswith("/session/") and self.headers.get("Authorization", "").removeprefix("Bearer ") not in self.cloud.access:
            return self.reply(401, {"error": {"code": 401, "message": "Invalid Credentials"}})
        if host.startswith("www."):
            return self.google(path, query, body)
        return self.microsoft(path, query, body)

    def do_GET(self):
        try:
            self.handle_one()
        except Exception as error:
            self.cloud.problems.append(f"{self.command} {self.headers.get('Host')} {self.path}: {error!r}")
            self.reply(500, {"error": {"message": repr(error)}})

    do_POST = do_PUT = do_PATCH = do_DELETE = do_HEAD = do_GET

    def token(self, host, form):
        cloud = self.cloud
        if form.get("client_secret") != "fake-client-secret":
            return self.reply(401, {"error": "invalid_client"})
        if form["grant_type"] == "refresh_token" and (cloud.signed_out or form["refresh_token"] not in cloud.refresh):
            return self.reply(400, {"error": "invalid_grant", "error_description": "Token has been expired or revoked."})
        if form["grant_type"] == "authorization_code" and (form["code"] != "good" or not form.get("code_verifier")):
            return self.reply(400, {"error": "invalid_grant"})
        answer = cloud.new_token() | {"scope": "https://www.googleapis.com/auth/drive.file" if "google" in host else "Files.ReadWrite"}
        if "google" in host and form["grant_type"] == "refresh_token":
            del answer["refresh_token"]  # Google keeps the old one
        return self.reply(200, answer)

    def google(self, path, query, body):
        drive = self.cloud.drives["google"]

        def show(item):
            out = {"id": item["id"], "name": item["name"], "parents": [item["parent"]], "trashed": False, "modifiedTime": "2026-12-25T00:00:00.000Z",
                   "createdTime": "2026-12-25T00:00:00.000Z", "mimeType": FOLDER if item["folder"] else "application/octet-stream", "capabilities": {"canDownload": True}}
            if not item["folder"]:
                out |= {"size": str(len(item["data"])), "md5Checksum": hashlib.md5(item["data"]).hexdigest(), "sha1Checksum": hashlib.sha1(item["data"]).hexdigest(),
                        "sha256Checksum": hashlib.sha256(item["data"]).hexdigest()}
            return out

        if path == "/drive/v3/about":
            return self.reply(200, {"user": {"permissionId": self.cloud.account}, "storageQuota": {}, "importFormats": {}, "exportFormats": {}})
        if path.startswith("/upload/drive/v3/files"):
            return self.google_upload(drive, show, path, query, body)
        if path == "/drive/v3/files" and self.command == "GET":
            return self.reply(200, {"files": [show(i) for i in drive.items.values() if self.matches(i, query.get("q", ""))]})
        if path == "/drive/v3/files":
            meta = json.loads(body)
            return self.reply(200, show(drive.add(meta.get("parents", ["root"])[0], meta["name"], meta.get("mimeType") == FOLDER)))
        item = drive.items.get(path.removeprefix("/drive/v3/files/"))
        if not item:
            return self.reply(404, {"error": {"code": 404, "message": "File not found", "errors": [{"reason": "notFound"}]}})
        if self.command == "DELETE":
            drive.delete(item)
            return self.reply(204)
        if query.get("alt") == "media":
            return self.content(item["data"])
        return self.reply(200, show(item))

    @staticmethod
    def matches(item, q):
        if item["id"] == "root":
            return False
        parents = re.findall(r"'([^']+)' in parents", q)
        names = re.findall(r"name='((?:[^'\\]|\\.)*)'", q)
        return (not parents or item["parent"] in parents) and (not names or item["name"] in names) and (
            f"mimeType='{FOLDER}'" not in q or item["folder"]) and (f"mimeType!='{FOLDER}'" not in q or not item["folder"])

    def google_upload(self, drive, show, path, query, body):
        if query["uploadType"] == "multipart":
            mark = re.search(r'boundary="?([^";]+)', self.headers["Content-Type"])[1].encode()
            parts = [p.split(b"\r\n\r\n", 1)[1].removesuffix(b"\r\n") for p in body.split(b"--" + mark)[1:-1]]
            meta, data = json.loads(parts[0]), parts[1]
            return self.reply(200, show(drive.add(meta["parents"][0], meta["name"], data=data)))
        if "upload_id" not in query:
            key = str(len(self.cloud.uploads))
            self.cloud.uploads[key] = (json.loads(body), bytearray())
            return self.reply(200, None, Location=f"https://www.googleapis.com/upload/drive/v3/files?uploadType=resumable&upload_id={key}")
        meta, data = self.cloud.uploads[query["upload_id"]]
        data += body
        total = self.headers["Content-Range"].rsplit("/")[1]
        if total == "*" or len(data) < int(total):
            return self.reply(308, None, Range=f"bytes=0-{len(data) - 1}")
        return self.reply(200, show(drive.add(meta["parents"][0], meta["name"], data=bytes(data))))

    def microsoft(self, path, query, body):
        drive = self.cloud.drives["microsoft"]

        def show(item):
            out = {"id": item["id"], "name": item["name"], "size": len(item["data"]), "lastModifiedDateTime": "2026-12-25T00:00:00Z", "createdDateTime": "2026-12-25T00:00:00Z",
                   "parentReference": {"driveId": self.cloud.account, "id": item["parent"]}, "fileSystemInfo": {"lastModifiedDateTime": "2026-12-25T00:00:00Z"}}
            return out | ({"folder": {"childCount": 0}} if item["folder"] else {"file": {"hashes": {}}})

        if path == "/v1.0/me/drive":
            return self.reply(200, {"id": self.cloud.account, "driveType": "personal"})
        if path.startswith("/session/"):
            parent, name, data = self.cloud.uploads[path]
            data += body
            if len(data) < int(self.headers["Content-Range"].rsplit("/")[1]):
                return self.reply(202, {"nextExpectedRanges": [f"{len(data)}-"]})
            return self.reply(201, show(drive.add(parent, name, data=bytes(data))))
        place = path.removeprefix(f"/v1.0/drives/{self.cloud.account}").removeprefix("/items/").removeprefix("/")
        if place == path:
            return self.reply(404, {"error": {"code": "itemNotFound", "message": "another drive"}})
        target, _, action = place.partition(":/") if ":/" in place else (place, "", "")
        if ":/" in place:  # <id>:/<path>:/<action>
            name, _, action = action.partition(":")
        else:
            target, _, action = place.partition("/")
            name = ""
        action = action.strip("/")
        parent = drive.items.get(target.split("!")[-1])
        folder, _, last = name.rpartition("/")
        item = drive.find(name, parent["id"]) if parent else None
        if action == "createUploadSession":
            into = drive.find(folder, parent["id"])
            session = f"/session/{len(self.cloud.uploads)}"
            self.cloud.uploads[session] = (into["id"], last, bytearray())
            return self.reply(200, {"uploadUrl": "https://graph.microsoft.com" + session, "expirationDateTime": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(time.time() + 3600))})
        if action == "content" and self.command == "PUT":
            into = drive.find(folder, parent["id"])
            if item:
                item["data"] = body
            return self.reply(201, show(item or drive.add(into["id"], last, data=body)))
        if not item:
            return self.reply(404, {"error": {"code": "itemNotFound", "message": "Item does not exist"}})
        if action == "children" and self.command == "GET":
            return self.reply(200, {"value": [show(i) for i in drive.children(item["id"])]})
        if action == "children":
            return self.reply(201, show(drive.add(item["id"], json.loads(body)["name"], folder=True)))
        if action == "content":
            return self.content(item["data"])
        if self.command == "DELETE":
            drive.delete(item)
            return self.reply(204)
        return self.reply(200, show(item))
