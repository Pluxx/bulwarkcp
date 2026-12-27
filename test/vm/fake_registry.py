"""Git repositories and an image registry over HTTPS, for apps.sh. Standard library only. It answers on a public-looking address in a network
namespace of its own, because the panel fetches from nowhere else:
fake_registry.py <address> <certificate and key> <folder of the repositories> <static busybox>"""

import base64
import gzip
import hashlib
import http.server
import io
import json
import os
import re
import ssl
import subprocess
import sys
import tarfile

ADDRESS, CERTIFICATE, REPOSITORIES, BUSYBOX = sys.argv[1:]
LOGIN = "Basic " + base64.b64encode(b"robot:s3cret-word").decode()
MANIFEST, INDEX = "application/vnd.oci.image.manifest.v1+json", "application/vnd.oci.image.index.v1+json"
MACHINE = {"x86_64": "amd64", "aarch64": "arm64"}[os.uname().machine]
OTHER = "arm64" if MACHINE == "amd64" else "amd64"
blobs, manifests = {}, {}


def store(data):
    digest = "sha256:" + hashlib.sha256(data).hexdigest()
    blobs[digest] = data
    return digest


def layer(files, links=()):
    out = io.BytesIO()
    with tarfile.open(fileobj=out, mode="w") as t:
        for name, data in files.items():
            info = tarfile.TarInfo(name)
            info.size, info.mode = len(data), 0o755
            t.addfile(info, io.BytesIO(data))
        for name in links:
            info = tarfile.TarInfo("bin/" + name)
            info.type, info.linkname = tarfile.SYMTYPE, "busybox"
            t.addfile(info)
    return gzip.compress(out.getvalue(), 1), hashlib.sha256(out.getvalue()).hexdigest()


def image(name, layers, command, arch=MACHINE, claim=0):
    config = store(json.dumps({"architecture": arch, "os": "linux", "config": {"Cmd": command, "User": "65532:65532", "Env": ["PATH=/bin"]},
                               "rootfs": {"type": "layers", "diff_ids": ["sha256:" + plain for _, plain in layers]}}).encode())
    data = json.dumps({"schemaVersion": 2, "mediaType": MANIFEST,
                       "config": {"mediaType": "application/vnd.oci.image.config.v1+json", "digest": config, "size": len(blobs[config])},
                       "layers": [{"mediaType": "application/vnd.oci.image.layer.v1.tar+gzip", "digest": store(packed), "size": claim or len(packed)}
                                  for packed, _ in layers]}).encode()
    return publish(name, MANIFEST, data)


def publish(name, kind, data):
    digest = store(data)
    repository, tag = name.split(":")
    manifests[repository, tag] = manifests[repository, digest] = kind, data, digest
    return {"mediaType": kind, "digest": digest, "size": len(data)}


def bomb(size):
    """A layer with one file of zeros. It is packed in pieces, because it doesn't fit into the memory."""
    info = tarfile.TarInfo("zeros")
    info.size = size
    out, plain = io.BytesIO(), hashlib.sha256()
    with gzip.GzipFile(fileobj=out, mode="w", compresslevel=1) as z:
        for piece in [info.tobuf()] + [bytes(1 << 20)] * (size >> 20) + [bytes(10240)]:
            z.write(piece)
            plain.update(piece)
    return out.getvalue(), plain.hexdigest()


with open(BUSYBOX, "rb") as f:
    system = layer({"bin/busybox": f.read(), "tmp/.keep": b""}, subprocess.check_output([BUSYBOX, "--list"], text=True).replace("busybox\n", "").split())
SERVE = ["httpd", "-f", "-p", "8080", "-h", "/www"]
image("base:1", [system], ["sh"])
images = [image("app:1", [system, layer({"www/index.html": b"one"})], SERVE), image("other:1", [system], SERVE, OTHER)]
publish("app:2", INDEX, json.dumps({"schemaVersion": 2, "mediaType": INDEX, "manifests": [
    images[0] | {"platform": {"os": "linux", "architecture": MACHINE}}, images[1] | {"platform": {"os": "linux", "architecture": OTHER}},
    images[1] | {"platform": {"os": "unknown", "architecture": "unknown"}}]}).encode())
publish("foreign:1", INDEX, json.dumps({"schemaVersion": 2, "mediaType": INDEX, "manifests": [images[1] | {"platform": {"os": "linux", "architecture": OTHER}}]}).encode())
publish("twice:1", INDEX, json.dumps({"schemaVersion": 2, "mediaType": INDEX, "manifests": [
    entry | {"platform": {"os": "linux", "architecture": MACHINE}} for entry in (images[0], image("other:2", [system], ["sh"]))]}).encode())
image("private/app:1", [system, layer({"www/index.html": b"private"})], SERVE)
image("large:1", [system], SERVE, claim=900 << 20)
image("grows:1", [system, bomb(100 << 20)], ["sh"])
if os.environ.get("BOMB"):
    image("bomb:1", [bomb(int(os.environ["BOMB"]) << 20)], ["sh"])


class Handler(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *_):
        pass

    def answer(self, status, data=b"", **headers):
        self.send_response(status)
        for name, value in headers.items():
            self.send_header(name.replace("_", "-"), value)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(data)

    def do_GET(self):
        if self.path.startswith("/v2/"):
            return self.registry()
        return self.git()

    do_HEAD = do_POST = do_GET

    def registry(self):
        m = re.fullmatch(r"/v2/(.+)/(manifests|blobs)/([^/]+)", self.path.partition("?")[0])
        if (m is None or m[1].startswith("private/")) and self.headers.get("Authorization") != LOGIN:
            if m or self.headers.get("Authorization"):
                return self.answer(401, b'{"errors":[{"code":"UNAUTHORIZED","message":"authentication required"}]}', WWW_Authenticate='Basic realm="test"')
        if m is None:
            return self.answer(200, b"{}")
        if m[1] == "limited":
            return self.answer(429, b'{"errors":[{"code":"TOOMANYREQUESTS","message":"You have reached your pull rate limit"}]}')
        if m[2] == "manifests" and (m[1], m[3]) in manifests:
            kind, data, digest = manifests[m[1], m[3]]
            return self.answer(200, data, Content_Type=kind, Docker_Content_Digest=digest)
        if m[2] == "blobs" and m[3] in blobs:
            return self.answer(200, blobs[m[3]], Content_Type="application/octet-stream", Docker_Content_Digest=m[3])
        return self.answer(404, b'{"errors":[{"code":"MANIFEST_UNKNOWN","message":"manifest unknown"}]}')

    def git(self):
        path, _, query = self.path.partition("?")
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        env = {"PATH": os.environ["PATH"], "GIT_PROJECT_ROOT": REPOSITORIES, "GIT_HTTP_EXPORT_ALL": "1", "REQUEST_METHOD": self.command, "PATH_INFO": path,
               "QUERY_STRING": query, "CONTENT_TYPE": self.headers.get("Content-Type", ""), "CONTENT_LENGTH": str(len(body)),
               "HTTP_CONTENT_ENCODING": self.headers.get("Content-Encoding", ""), "GIT_PROTOCOL": self.headers.get("Git-Protocol", ""),
               "GIT_CONFIG_COUNT": "1", "GIT_CONFIG_KEY_0": "safe.directory", "GIT_CONFIG_VALUE_0": "*"}
        out = subprocess.run(["git", "http-backend"], input=body, env=env, capture_output=True).stdout
        head, _, data = out.partition(b"\r\n\r\n")
        fields = dict(line.split(": ", 1) for line in head.decode().splitlines())
        status = int(fields.pop("Status", "200").split()[0])
        self.answer(status, data, **{k.replace("-", "_"): v for k, v in fields.items() if k != "Content-Length"})


server = http.server.ThreadingHTTPServer((ADDRESS, 443), Handler)
context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
context.load_cert_chain(CERTIFICATE)
server.socket = context.wrap_socket(server.socket, server_side=True)
print("ready", flush=True)
server.serve_forever()
