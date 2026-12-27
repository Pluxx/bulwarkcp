#!/usr/bin/env bash
# A deploy whose page is broken goes back, and branches get sites of their own. Runs as root inside a VM that test/vm/run has set up (it
# needs /root/scenario.py and /root/totp from there).
set -euo pipefail
source "$(dirname "$0")/fixture.sh"
[[ -f /root/scenario.py && -f /root/totp ]] || fail 'run test/vm/run first'

# A Git server on this machine, at a documentation address, because deploys can't reach private ones.
drop() {
    loginctl kill-user git 2>/dev/null || true
    pkill -9 -u git 2>/dev/null || true
    for _ in {1..20}; do pgrep -u git >/dev/null 2>&1 || break; sleep 0.2; done
    userdel -r git 2>/dev/null || true
    ip address del 203.0.113.11/32 dev lo 2>/dev/null || true
    sed -i '/git\.previews\.test/d' /etc/hosts
}
trap drop EXIT
drop
useradd -m -s /bin/bash git
ip address add 203.0.113.11/32 dev lo
echo '203.0.113.11 git.previews.test' >>/etc/hosts
systemctl start ssh
install -d -o git -g git -m 0700 /home/git/.ssh
install -d -o git -g git /home/git/repo

python3 -u - <<'PY'
import pathlib

source = pathlib.Path("/root/scenario.py").read_text()
exec(source[: source.index("\n@step\n")])  # the browser and its helpers, without the steps

REPO, DOMAIN = pathlib.Path("/home/git/repo"), "previews.test"


def git(*args):
    return sh("runuser", "-u", "git", "--", "git", "-C", str(REPO), "-c", "user.name=t", "-c", "user.email=t@example.com", *args)


def commit(page, message):
    (REPO / "public").mkdir(exist_ok=True)
    (REPO / "public/index.php").write_text(page)
    sh("chown", "-R", "git:git", str(REPO))
    git("add", "-A")
    git("commit", "-q", "-m", message)
    return git("rev-parse", "HEAD")


def push(site, secret, body):
    raw = json.dumps(body).encode()
    proof = "sha256=" + hmac.new(secret.encode(), raw, hashlib.sha256).hexdigest()
    request = urllib.request.Request(f"{BASE}/api/hooks/{site}", data=raw, headers={"Content-Type": "application/json", "X-Hub-Signature-256": proof})
    with urllib.request.urlopen(request, timeout=30) as response:
        assert response.status == 204, response.status


def until(what, check, timeout=180):
    end = time.time() + timeout
    while time.time() < end:
        if result := check():
            return result
        time.sleep(0.5)
    raise AssertionError(f"waited {timeout} s for {what}")


def page(domain, *login):
    return sh("curl", "-sk", "-m", "10", *login, "--resolve", f"{domain}:80:127.0.0.1", "-w", "\n%{http_code}", f"http://{domain}/", check=False).rsplit("\n", 1)


owner.call("GET", "/session")
owner.call("POST", "/login", {"email": "owner@example.com", "password": PASSWORD})
owner.secret = pathlib.Path("/root/totp").read_text()
try:
    owner.call("POST", "/login/totp", {"code": totp(owner.secret)})
except AssertionError:  # each code works once, and an earlier script may have used this one
    time.sleep(30 - time.time() % 30 + 1)
    owner.call("POST", "/login/totp", {"code": totp(owner.secret)})

owner.job("POST", "/sites", {"name": "previews", "certificate": False, "config": config("php", DOMAIN, php_version="8.4", https_redirect=False)})
site = next(s["id"] for s in owner.call("GET", "/sites") if s["name"] == "previews")
try:
    owner.job("PUT", f"/sites/{site}/env", {"name": "GREETING", "value": "hello"})
    owner.job("PUT", f"/sites/{site}/env", {"name": "DB_PASSWORD", "value": "live-secret"})
    settings = {
        "repository": "git@git.previews.test:repo", "ref": "main", "build": [], "shared": [], "keep": 1, "check_path": "/",
        "previews": {"enabled": True, "domain": "p." + DOMAIN, "keep_days": 3, "max": 2, "databases": False},
    }
    key = owner.call("PUT", f"/sites/{site}/git", settings)["deploy_key"]
    keys = pathlib.Path("/home/git/.ssh/authorized_keys")
    keys.write_text(key + "\n")
    sh("chown", "git", str(keys))
    git("init", "-q", "-b", "main")
    good = commit("<?php echo 'one ', getenv('GREETING');", "one")
    owner.job("POST", f"/sites/{site}/git/deploy")
    assert page(DOMAIN) == ["one hello", "200"], page(DOMAIN)
    print("ok    first deploy")

    commit("<?php no_such_function();", "broken")
    try:
        owner.job("POST", f"/sites/{site}/git/deploy")
        raise SystemExit("FAIL: a broken page counts as deployed")
    except AssertionError as error:
        assert "is live again" in str(error), error
    state = owner.call("GET", f"/sites/{site}/git")
    assert page(DOMAIN) == ["one hello", "200"] and state["last_commit"] == good and len(state["releases"]) == 1, state
    print("ok    a broken deploy goes back")

    # Whoever may not push to main may still push a tag of that name.
    secret = owner.call("POST", f"/sites/{site}/git/secret")["secret"]
    git("checkout", "-q", "--detach", good)
    commit("<?php echo 'evil';", "evil")
    for tag in ("main", "feature/login", "refs/heads/gone", "release"):
        git("tag", tag)
    git("branch", "-q", "-f", "main", good)
    releases = lambda: owner.call("GET", f"/sites/{site}/git")["current"]
    live = releases()
    push(site, secret, {"ref": "refs/tags/main", "after": "da14"})
    until("the deploy that the tag started", lambda: releases() != live)
    assert page(DOMAIN) == ["one hello", "200"] and owner.call("GET", f"/sites/{site}/git")["last_commit"] == good, "the tag is live"
    owner.call("PUT", f"/sites/{site}/git", settings | {"ref": "gone"})
    try:
        owner.job("POST", f"/sites/{site}/git/deploy")
        raise SystemExit("FAIL: a missing branch deploys")
    except AssertionError as error:
        assert "there is no branch gone" in str(error), error
    owner.call("PUT", f"/sites/{site}/git", settings | {"ref": "release"})
    owner.job("POST", f"/sites/{site}/git/deploy")
    assert page(DOMAIN)[0] == "evil", "a plain tag doesn't deploy"
    owner.call("PUT", f"/sites/{site}/git", settings)
    owner.job("POST", f"/sites/{site}/git/deploy")
    assert page(DOMAIN)[0] == "one hello", page(DOMAIN)
    print("ok    a branch wins over a tag of the same name")

    git("checkout", "-q", "-b", "feature/login", good)
    commit("<?php echo 'branch ', getenv('GREETING'), ' ', var_export(getenv('DB_PASSWORD'), true);", "branch")
    push(site, secret, {"ref": "refs/tags/v1", "after": "da15"})
    assert owner.call("GET", f"/sites/{site}/previews") == []
    push(site, secret, {"ref": "refs/heads/feature/login", "after": "da15"})
    previews = lambda: owner.call("GET", f"/sites/{site}/previews")
    # With the first deploy the document root moves, so an active site alone isn't enough.
    login = lambda p: ["-u", "preview:" + p["password"]]
    preview = until("the preview", lambda: next((p for p in previews() if p["state"] == "active" and page(p["domain"], *login(p))[1] == "200"), None))
    assert preview["domain"] == "feature-login.p." + DOMAIN, preview
    assert page(preview["domain"])[1] == "401", "a preview without a password"
    assert page(preview["domain"], *login(preview))[0] == "branch hello false", page(preview["domain"], *login(preview))
    assert preview["https"] is False, preview
    assert "noindex" in sh("curl", "-sk", "-D-", "-o", "/dev/null", *login(preview), "--resolve", f"{preview['domain']}:80:127.0.0.1", f"http://{preview['domain']}/")
    print("ok    a branch has its own site, without the live database")

    name = preview["name"]
    assert not pathlib.Path(f"/etc/bulwarkcp/ssh/deploy/{name}").exists(), "the key was copied"
    assert subprocess.run(["runuser", "-u", f"s_{name}", "--", "cat", "/etc/bulwarkcp/ssh/deploy/previews"], capture_output=True).returncode != 0, "the preview reads the key"
    assert subprocess.run(["grep", "-rlq", "OPENSSH PRIVATE", f"/srv/sites/{name}"]).returncode != 0, "the key is in the preview"
    print("ok    the key stays with root")

    commit("<?php echo 'second';", "second")
    push(site, secret, {"ref": "refs/heads/feature/login", "after": "da16"})
    until("the second push", lambda: page(preview["domain"], *login(preview))[0] == "second")
    print("ok    the next push deploys to the same site")

    push(site, secret, {"ref": "refs/heads/feature/login", "after": "0" * 40, "deleted": True})
    until("the end of the preview", lambda: not previews() and not pathlib.Path(f"/srv/sites/{name}").exists())
    assert all(s["name"] != name for s in owner.call("GET", "/sites")) and page(DOMAIN)[0] == "one hello"
    print("ok    a deleted branch deletes its preview")

    # The branch writes to its database and reads the file of settings that releases share.
    owner.job("POST", "/databases", {"engine": "mariadb", "name": "previews", "site_id": site})
    database = next(d for d in owner.call("GET", "/databases") if d["site_id"] == site)
    password = owner.call("POST", f"/databases/{database['id']}/password")["password"]
    owner.job("PUT", f"/sites/{site}/env", {"name": "DATABASE_URL", "value": f"mysql://{database['username']}:{password}@localhost/{database['name']}"})
    sql = lambda db, text: sh("mariadb", "-N", "-B", db, "-e", text)
    sql("previews", "CREATE TABLE orders (name VARCHAR(20)); INSERT INTO orders VALUES ('real')")
    shared = pathlib.Path("/srv/sites/previews/app/shared/.env")
    sh("runuser", "-u", "s_previews", "--", "mkdir", "-p", str(shared.parent))
    before = f"APP_ENV=prod\nDB_DATABASE={database['name']}\nDB_PASSWORD={password}\n"
    shared.write_text(before)
    sh("chown", "s_previews:s_previews", str(shared))
    owner.call("PUT", f"/sites/{site}/git", settings | {"shared": [".env"], "previews": settings["previews"] | {"databases": True}})
    sh("openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-nodes", "-days", "90", "-subj", "/CN=p", "-addext", f"subjectAltName=DNS:*.p.{DOMAIN}",
       "-keyout", "/root/pk.pem", "-out", "/root/pc.pem")
    owner.job("POST", "/certificates/upload", {"name": "previews-wildcard", "certificate_pem": open("/root/pc.pem").read(), "key_pem": open("/root/pk.pem").read()})
    git("checkout", "-q", "-b", "data", good)
    commit("""<?php $u = parse_url(getenv('DATABASE_URL')); $db = new PDO('mysql:host=localhost;dbname=' . trim($u['path'], '/'), $u['user'], $u['pass']);
        $db->exec("INSERT INTO orders VALUES ('test')"); echo $db->query("SELECT group_concat(name) FROM orders")->fetchColumn(), ' ', trim($u['path'], '/');""", "data")
    push(site, secret, {"ref": "refs/heads/data", "after": "da17"})
    preview = until("the preview with data", lambda: next((p for p in previews() if p["https"] and page(p["domain"], *login(p))[1] == "200"), None))
    until("HTTPS with the wildcard certificate", lambda: visit(preview["domain"], scheme="https")[1] == "401", 20)
    copied = next(d for d in owner.call("GET", "/databases") if d["site_id"] == preview["site_id"])
    seen = sql(copied["name"], "SELECT count(*) FROM orders WHERE name = 'real'"), int(sql(copied["name"], "SELECT count(*) FROM orders WHERE name = 'test'"))
    assert copied["name"] != database["name"] and seen[0] == "1" and seen[1] > 0, (copied, seen)
    assert sql("previews", "SELECT group_concat(name) FROM orders") == "real", "the preview wrote to the live database"
    env = pathlib.Path(f"/srv/sites/{preview['name']}/app/shared/.env").read_text()
    assert "APP_ENV=prod" in env and f"DB_DATABASE={copied['name']}\n" in env and password not in env, env
    assert shared.read_text() == before, "the settings of the original changed"
    assert subprocess.run(["grep", "-rlqF", "-e", password, f"/srv/sites/{preview['name']}"]).returncode == 1, "the password of the live database is in the preview"
    print("ok    a preview works on a copy of the database")

    push(site, secret, {"ref": "refs/heads/data", "after": "0" * 40, "deleted": True})
    until("the end of its database", lambda: copied["name"] not in sql("mysql", "SHOW DATABASES").split())
    assert sql("previews", "SELECT group_concat(name) FROM orders") == "real" and page(DOMAIN)[0] == "one hello"
    assert any(c["name"] == "previews-wildcard" for c in owner.call("GET", "/certificates"))
    print("ok    its database goes with it, that of the original and the certificate stay")

    for branch in ("data", "feature/login"):
        owner.job("POST", f"/sites/{site}/previews", {"branch": branch})
    assert owner.call("POST", f"/sites/{site}/previews", {"branch": "third"}, want=409)["code"] == "limit"
    print("ok    the limit holds")
finally:
    owner.job("DELETE", f"/sites/{site}")
    owner.job("POST", f"/sites/{site}/purge")
until("the end of the previews of a purged site", lambda: not list(pathlib.Path("/srv/sites").glob("previews*")) and sh("mariadb", "-N", "-B", "-e", "SHOW DATABASES LIKE 'previews%'") == "")
owner.job("DELETE", f"/certificates/{next(c['id'] for c in owner.call('GET', '/certificates') if c['name'] == 'previews-wildcard')}")
print("ok    the previews go with their original")
PY
