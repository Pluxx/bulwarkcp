"""Apps in containers through the panel: from a Git repository and from an image, updates, failures, going back, backups, other people,
hostile input and networks. Needs 3 GB of memory and the internet (Docker Hub, ghcr.io, Go modules). After test/vm/run, with
test/vm/goapp in /root/goapp: python3 /root/apps_panel.py [part…]"""

import pathlib
import socket
import subprocess
import sys
import threading

if not socket.gethostname().startswith("bcp-"):
    raise SystemExit("only for the test VMs")

source = pathlib.Path("/root/scenario.py").read_text()
exec(source[: source.index("\n@step\n")])  # the browser and its helpers, without the steps
exec(source[source.index("\ndef sign_up(") : source.index("\n@step\ndef customers_stay")])

SECRET = "key-4711&\"$HOME %"  # a value that quoting could break
HOST = "203.0.113.10"  # a documentation address: builds and fetches can't reach private ones
REPO = pathlib.Path("/home/git/notes")


def sign_in():
    owner.call("GET", "/session")
    owner.call("POST", "/login", {"email": "owner@example.com", "password": PASSWORD})
    owner.secret = pathlib.Path("/root/totp").read_text()
    try:
        owner.call("POST", "/login/totp", {"code": totp(owner.secret)})
    except AssertionError:  # a code works once: wait for the next
        time.sleep(31 - time.time() % 30)
        owner.call("POST", "/login/totp", {"code": totp(owner.secret)})


def git(*args, check=True):
    return sh("setpriv", "--reuid", "git", "--regid", "git", "--init-groups", "env", "HOME=/home/git", "git", "-C", str(REPO), "-c", "user.name=t", "-c", "user.email=t@example.com", *args, check=check)


def git_server():
    if not REPO.exists():
        sh("useradd", "-m", "-s", "/bin/bash", "git", check=False)
        sh("cp", "-r", "/root/goapp", str(REPO))
        sh("chown", "-R", "git:git", "/home/git")
        git("init", "-q", "-b", "main")
        with open("/etc/hosts", "a") as hosts:
            hosts.write(f"{HOST} git.bulwarkcp.test\n")
    if HOST not in sh("ip", "-4", "address", "show", "dev", "lo"):
        sh("ip", "address", "add", f"{HOST}/32", "dev", "lo")


def commit(version, broken=""):
    (REPO / "cmd/server/release.go").write_text(f'package main\n\nconst (\n\tversion = "{version}"\n\tbroken  = "{broken}"\n)\n')
    git("add", "-A")
    git("commit", "-q", "--allow-empty", "-m", version)
    return git("rev-parse", "HEAD")


def app_config(**more):
    base = {
        "source": "git", "image": "", "registry_user": "", "folder": "", "dockerfile": "", "package": "", "port": 8080, "health_path": "/health",
        "commands": {"start": [], "migrate": [], "backup": [], "restore": []}, "volumes": [], "limits": {"memory_mb": 768, "cpu_percent": 150, "tasks": 400},
        "build": {"minutes": 10, "memory_mb": 1024}, "database": False, "read_only": True, "upload_mb": 2, "streaming": True,
    }
    return base | more


def create(name, settings, env=None, **more):
    if any(a["name"] == name for a in owner.call("GET", "/container-apps")):  # of a run that stopped halfway
        owner.job("DELETE", app_path(name), timeout=600)
    body = {"name": name, "domains": [f"{name}.test"], "certificate": False, "config": settings, "env": env or []} | more
    owner.job("POST", "/container-apps", body, timeout=900)
    return next(a["site_id"] for a in owner.call("GET", "/container-apps") if a["name"] == name)


def app_path(name):
    return next(f"/sites/{a['site_id']}/container-app" for a in owner.call("GET", "/container-apps") if a["name"] == name)


def details(name):
    return owner.call("GET", app_path(name))


def live(name):
    return next(r for r in details(name)["releases"] if r["state"] == "live")


def leaks(text):
    return "4711" in text or re.search(r"postgres://app:(?!\*\*\*)", text)


def fails(method, path, body=None, says=""):
    try:
        owner.job(method, path, body, timeout=900)
    except AssertionError as error:
        assert says in str(error), error
        assert not leaks(str(error)), "a secret in the job"
        return
    raise AssertionError(f"{method} {path} worked")


def get(domain, path="/"):
    body, status = visit(domain, path)
    assert status == "200", f"{domain}{path}: {status} {body[:300]}"
    return body


def post(domain, path, text):
    args = ["curl", "-s", "-m", "20", "--resolve", f"{domain}:80:127.0.0.1", "-w", "\n%{http_code}", "--data-binary", "@-", f"http://{domain}{path}"]
    return subprocess.run(args, input=text, capture_output=True, text=True).stdout.rsplit("\n", 1)


def from_git():
    git_server()
    commit("one")
    owner.job("PUT", "/features/docker", {"enabled": True}, timeout=900)
    settings = app_config(database=True, volumes=[{"name": "data", "path": "/data"}])
    settings["commands"]["migrate"] = ["migrate"]
    site = create("notes", settings, [{"name": "API_KEY", "value": SECRET}], repository="git@git.bulwarkcp.test:notes", ref="main", start=False)
    new = details("notes")
    assert new["app"]["state"] == "new" and new["app"]["release"] == 0 and not new["containers"], new
    assert new["pauses"] and new["env"] == ["API_KEY"] and SECRET not in json.dumps(new), new
    fails("POST", f"/sites/{site}/container-app/update")  # the key isn't known there yet
    assert details("notes")["app"]["release"] == 0, "a failed first release counts"
    keys = pathlib.Path("/home/git/.ssh")
    keys.mkdir(mode=0o700, exist_ok=True)
    (keys / "authorized_keys").write_text(owner.call("GET", f"/sites/{site}/git")["deploy_key"] + "\n")
    sh("chown", "-R", "git:git", str(keys))
    owner.job("POST", f"/sites/{site}/container-app/update", timeout=900)
    now = details("notes")
    assert now["app"]["state"] == "active" and now["healthy"] and now["memory"], now
    release = live("notes")
    assert release["commit"] == git("rev-parse", "HEAD") and release["image_id"].startswith("sha256:"), release
    assert get("notes.test", "/version") == "one"
    assert get("notes.test", "/env?name=API_KEY") == SECRET, "the value arrived changed"


def container():
    facts = get("notes.test", "/self")
    assert "uid=65532 root_writable=false socket=false" in facts, facts
    for line in ("CapEff:\t0000000000000000", "CapBnd:\t0000000000000000", "NoNewPrivs:\t1", "Seccomp:\t2"):
        assert line in facts, (line, facts)
    assert post("notes.test", "/notes", "first")[1] == "200" and get("notes.test", "/notes") == "first"
    assert post("notes.test", "/file", "in the volume")[1] == "200" and get("notes.test", "/file") == "in the volume"
    assert post("notes.test", "/upload", "x" * 1_500_000) == ["1500000", "200"]
    assert post("notes.test", "/upload", "x" * 3_000_000)[1] == "413", "the upload limit doesn't hold"
    started = time.time()
    events = subprocess.Popen(["curl", "-sN", "--resolve", "notes.test:80:127.0.0.1", "http://notes.test/events"], stdout=subprocess.PIPE)
    first = events.stdout.read(8)
    waited = time.time() - started
    assert first == b"data: 0\n" and waited < 0.8, (first, waited)
    events.kill()
    with socket.create_connection(("127.0.0.1", 80), 5) as conn:
        conn.sendall(b"GET /socket HTTP/1.1\r\nHost: notes.test\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: eA==\r\nSec-WebSocket-Version: 13\r\n\r\n")
        conn.settimeout(5)
        answer = b""
        while b"hello" not in answer and (part := conn.recv(4096)):
            answer += part
    assert b" 101 " in answer and answer.endswith(b"hello"), answer
    for service in ("app", "database"):
        logs = json.dumps(owner.call("GET", app_path("notes") + f"/logs?service={service}&lines=200"))
        assert not leaks(logs), logs[:2000]
    assert "started with" in json.dumps(owner.call("GET", app_path("notes") + "/logs?service=app&lines=200&search=started"))


def update_and_failures():
    path = app_path("notes")
    commit("two")
    owner.job("POST", path + "/update", timeout=900)
    assert get("notes.test", "/version") == "two" and get("notes.test", "/notes") == "first" and get("notes.test", "/file") == "in the volume"
    good = live("notes")["number"]
    commit("three", "migration")
    fails("POST", path + "/update", says="exit code")
    assert get("notes.test", "/version") == "two" and get("notes.test", "/notes") == "first", "the database of the failed migration stayed"
    assert live("notes")["number"] == good
    commit("four", "health")
    fails("POST", path + "/update")
    assert get("notes.test", "/version") == "two" and get("notes.test", "/notes") == "first"
    states = {r["number"]: r["state"] for r in details("notes")["releases"]}
    assert states[good] == "live" and list(states.values()).count("live") == 1 and "failed" in states.values(), states
    commit("five")
    owner.job("POST", path + "/update", timeout=900)
    assert post("notes.test", "/notes", "second")[1] == "200"
    audit = [e for e in owner.call("GET", "/audit") if "app" in e["action"].lower()]
    assert audit and "4711" not in json.dumps(audit), "the audit log"


def go_back():
    path = app_path("notes")
    releases = details("notes")["releases"]
    before = next(r for r in releases if r["state"] == "ready")
    newest = live("notes")["number"]
    if get("notes.test", "/version") == "two":  # a second run of this part
        newest = max(r["number"] for r in releases if r["state"] == "ready")
        before = {"number": live("notes")["number"]}
    else:
        owner.job("POST", f"{path}/releases/{before['number']}/activate", {"load_dump": False}, timeout=600)
    assert get("notes.test", "/version") == "two" and get("notes.test", "/notes") == "first,second"
    owner.job("POST", f"{path}/releases/{newest}/activate", {"load_dump": False}, timeout=600)
    assert get("notes.test", "/version") == "five" and get("notes.test", "/notes") == "first,second"
    with_dump = next(r for r in details("notes")["releases"] if r["has_dump"] and r["number"] == before["number"])
    owner.job("POST", f"{path}/releases/{with_dump['number']}/activate", {"load_dump": True}, timeout=600)
    assert get("notes.test", "/notes") == "first", "the dump wasn't loaded"
    other = next(r for r in details("notes")["releases"] if r["state"] != "live")
    owner.job("DELETE", f"{path}/releases/{other['number']}")
    assert other["number"] not in [r["number"] for r in details("notes")["releases"]]
    owner.call("DELETE", f"{path}/releases/{live('notes')['number']}", want=409)


def backup_and_restore():
    stack = details("notes")["app"]["stack_id"]
    target = next((t for t in owner.call("GET", "/backup-targets") if t["name"] == "Apps"), None) or owner.call("POST", "/backup-targets", {"name": "Apps", "repository": "local:apps"})
    owner.call("PUT", f"/stacks/{stack}/backup-plan", {"target_id": target["id"], "hour": 3, "keep_daily": 7, "keep_weekly": 4, "keep_monthly": 6, "stop": True, "enabled": True})
    notes, file = get("notes.test", "/notes"), get("notes.test", "/file")
    owner.job("POST", f"/stacks/{stack}/backups", timeout=600)
    snapshot = max(owner.call("GET", f"/stacks/{stack}/backups"), key=lambda s: str(s.get("time") or s.get("created_at")))
    post("notes.test", "/notes", "after the backup")
    post("notes.test", "/file", "changed")
    owner.job("POST", f"/stacks/{stack}/backups/restore", {"snapshot": snapshot["id"], "settings": False}, timeout=600)
    until_ok("notes.test", "/health")
    assert (get("notes.test", "/notes"), get("notes.test", "/file")) == (notes, file)


def until_ok(domain, path, seconds=60):
    end = time.time() + seconds
    while visit(domain, path)[1] != "200":
        assert time.time() < end, f"{domain}{path} doesn't come back"
        time.sleep(0.5)


def own_dockerfile():
    """Nobody enters the path of the Dockerfile. The program in it is not even written in Go here."""
    git_server()  # its address is gone after a restart
    for branch, version in (("own", "v1.10.4"), ("own-next", "v1.11.0")):
        git("branch", "-D", branch, check=False)  # of an earlier run
        git("checkout", "-q", "--orphan", branch)
        git("rm", "-rfq", ".")
        (REPO / "Dockerfile").write_text(f"FROM ghcr.io/traefik/whoami:{version}\n")
        git("add", "Dockerfile")
        git("commit", "-q", "-m", branch)
        git("checkout", "-q", "-f", "main")
    env = [{"name": "WHOAMI_PORT_NUMBER", "value": "8080"}]
    site = create("own", app_config(), env, repository="git@git.bulwarkcp.test:notes", ref="own", start=False)
    with open("/home/git/.ssh/authorized_keys", "a") as keys:
        keys.write(owner.call("GET", f"/sites/{site}/git")["deploy_key"] + "\n")
    owner.job("POST", app_path("own") + "/update", timeout=900)
    assert live("own")["commit"] == git("rev-parse", "own") and "Hostname:" in get("own.test", "/")
    # "Save and start" after a change of the branch alone builds that branch.
    owner.call("PUT", f"/sites/{site}/git", {"repository": "git@git.bulwarkcp.test:notes", "ref": "own-next", "build": [], "shared": [], "keep": 5})
    owner.job("PUT", app_path("own"), {"config": app_config(), "env": [{"name": "WHOAMI_PORT_NUMBER"}]}, timeout=900)
    assert live("own")["commit"] == git("rev-parse", "own-next"), "the old code runs"


def from_image():
    settings = app_config(source="image", image="ghcr.io/miniflux/miniflux:2.3.6", database=True, health_path="/healthcheck")
    settings["commands"]["migrate"] = ["/usr/bin/miniflux", "-migrate"]
    create("feeds", settings, [{"name": "LISTEN_ADDR", "value": "0.0.0.0:8080"}])
    first = live("feeds")
    assert first["digest"].startswith("sha256:") and "Miniflux" in get("feeds.test", "/"), first
    settings["image"] = "ghcr.io/miniflux/miniflux:2.3.7"
    owner.job("PUT", app_path("feeds"), {"config": settings, "env": [{"name": "LISTEN_ADDR"}]}, timeout=900)
    second = live("feeds")
    assert second["digest"] != first["digest"] and "Miniflux" in get("feeds.test", "/"), second


def without_a_pause():
    settings = app_config(source="image", image="ghcr.io/traefik/whoami:v1.10.4", health_path="/health")
    env = [{"name": "WHOAMI_PORT_NUMBER", "value": "8080"}]
    create("who", settings, env)
    assert not details("who")["pauses"]
    answers, stop = [], threading.Event()

    def visitor():
        while not stop.is_set():
            answers.append(visit("who.test", "/")[1])
            time.sleep(0.05)

    thread = threading.Thread(target=visitor)
    thread.start()
    settings["image"] = "ghcr.io/traefik/whoami:v1.11.0"
    owner.job("PUT", app_path("who"), {"config": settings, "env": [{"name": "WHOAMI_PORT_NUMBER"}]}, timeout=900)
    settings["port"] = 8099  # nothing listens there
    fails("PUT", app_path("who"), {"config": settings, "env": [{"name": "WHOAMI_PORT_NUMBER"}]})
    time.sleep(1)
    stop.set()
    thread.join()
    assert len(answers) > 20 and set(answers) == {"200"}, {a: answers.count(a) for a in set(answers)}
    assert live("who")["image"].endswith("v1.11.0") and len(details("who")["containers"]) == 1, details("who")


def other_people():
    limits = {"sites": 2, "databases": 1, "disk_mb": 500, "memory_mb": 1024, "cpu_percent": 200, "shell": False}
    notes, feeds = app_path("notes"), app_path("feeds")
    person = next((u for u in owner.call("GET", "/users") if u["email"] == "gast@example.com"), None)
    if person:
        owner.call("DELETE", f"/users/{person['id']}")
    guest = sign_up(owner.call("POST", "/users/invite", {"email": "gast@example.com", "role": "customer", "customer": limits}), "gast@example.com")
    for method, path, body in [("GET", "", None), ("POST", "/update", None), ("POST", "/action", {"action": "stop"}), ("GET", "/logs?service=app", None), ("POST", "/releases/1/activate", {"load_dump": False})]:
        guest.call(method, notes + path, body, want=404)
    guest.call("GET", "/container-apps", want=403)
    guest.call("POST", "/container-apps", {"name": "mine", "domains": ["mine.test"], "certificate": False, "config": app_config(), "env": []}, want=403)
    person = next(u for u in owner.call("GET", "/users") if u["email"] == "gast@example.com")
    owner.call("PUT", f"/users/{person['id']}", {"role": "customer", "disabled": False, "site_ids": [int(notes.split("/")[2])], "customer": limits})
    seen = guest.call("GET", notes)
    assert not seen["env"] and "4711" not in json.dumps(seen) and seen["app"]["name"] == "notes", seen
    guest.call("GET", feeds, want=404)
    guest.call("PUT", notes, {"config": app_config(), "env": []}, want=403)
    guest.call("DELETE", notes, want=403)
    guest.call("PUT", notes.replace("container-app", "git"), {"repository": "https://github.com/octocat/Hello-World.git", "ref": "master", "build": [], "shared": [], "keep": 3}, want=403)
    guest.job("POST", notes + "/action", {"action": "restart"})
    until_ok("notes.test", "/health")
    owner.call("DELETE", notes.replace("/container-app", ""), want=409)
    owner.call("DELETE", f"/stacks/{details('notes')['app']['stack_id']}", want=409)


def hostile_input():
    path, stored = app_path("who"), details("who")["config"]
    marker = pathlib.Path("/tmp/bcp-injected")
    evil = ["$(touch /tmp/bcp-injected)", "`touch /tmp/bcp-injected`", "x; touch /tmp/bcp-injected", "a\nprivileged: true", "${DB_PASSWORD}", "../../etc/passwd", "--privileged", "'\"}]"]
    env = [{"name": "WHOAMI_PORT_NUMBER"}]
    for text in evil:
        for field in ("image", "registry_user", "health_path"):
            owner.call("PUT", path, {"config": stored | {field: text}, "env": env}, want=422)
        for volume in ({"name": text, "path": "/data"}, {"name": "data", "path": text}, {"name": "data", "path": "/data:" + text}):
            owner.call("PUT", path, {"config": stored | {"volumes": [volume]}, "env": env}, want=422)
        owner.call("PUT", path, {"config": stored, "env": env + [{"name": text, "value": "x"}]}, want=422)
        for name in ("name", "repository", "ref"):
            body = {"name": "evil", "domains": ["evil.test"], "certificate": False, "config": app_config(), "env": [], "repository": "https://github.com/octocat/Hello-World.git", "ref": "master"}
            owner.call("POST", "/container-apps", body | {name: text}, want=422)
        for field in ("folder", "dockerfile", "package"):
            body = {"name": "evil", "domains": ["evil.test"], "certificate": False, "config": app_config(**{field: text}), "env": [], "repository": "https://github.com/octocat/Hello-World.git", "ref": "master", "start": False}
            code = field_code(body)
            assert code == 422, (field, text, code)
    for volume in ("/", "/proc", "/etc/../proc", "/sys/x"):
        owner.call("PUT", path, {"config": stored | {"volumes": [{"name": "data", "path": volume}]}, "env": env}, want=422)
    # Arguments and values may hold anything: they must arrive as they are.
    text = "$(touch /tmp/bcp-injected) ${DB_PASSWORD} $$ '\" # \\"
    owner.job("PUT", path, {"config": stored | {"commands": stored["commands"] | {"start": ["--name", text]}}, "env": env}, timeout=600)
    assert text in get("who.test", "/"), get("who.test", "/")
    owner.job("PUT", path, {"config": stored, "env": env}, timeout=600)
    assert not marker.exists() and not sh("find", "/srv/stacks", "-name", "bcp-injected", check=False), "a command ran"


def field_code(body):
    """422, or 202 for a value that is only a strange name; then the build must not have run it."""
    try:
        answer = owner.call("POST", "/container-apps", body, want=422)
    except AssertionError as error:
        return str(error)
    return 422 if answer else 0


def networks():
    own = {p for p in listening() if p[1] >= 1024}
    feeds_port = next(port for _, port in own if "c_feeds" in port_owner(port))  # pasta listens everywhere, and nft closes that
    server = sh("hostname", "-I").split()[0]
    targets = [f"{a}:{feeds_port}" for a in ("127.0.0.1", "10.0.2.2", "10.0.2.100", server, HOST)] + [f"{a}:{p}" for a in ("127.0.0.1", "10.0.2.2", server) for p in (8443, 844, 22, 3306, 5432)] + ["169.254.169.254:80", "feeds-database-1:5432", "feeds-app-a-1:8080"]
    reached = [t for t in targets if get("notes.test", f"/reach?address={t}") == "yes"]
    assert not reached, reached
    assert get("notes.test", "/reach?address=database:5432") == "yes", "its own database"
    assert get("notes.test", "/reach?address=go.dev:443") == "yes", "the internet"
    print("    listening for the look from outside:", " ".join(sorted(f"{a}:{p}" for a, p in listening())))


def listening():
    return {(line.split()[3].rsplit(":", 1)[0].split("%")[0], int(line.split()[3].rsplit(":", 1)[1])) for line in sh("ss", "-ltnH").splitlines()}


def port_owner(port):
    pids = re.findall(r"pid=(\d+)", sh("ss", "-ltnpH", f"sport = :{port}"))
    return " ".join(sh("ps", "-o", "user:32=", "-p", pid, check=False) for pid in pids)


def delete():
    for name in [a["name"] for a in owner.call("GET", "/container-apps")]:
        listed = details(name)["deletes"]
        assert listed, name
        path = app_path(name)
        site = path.replace("/container-app", "")
        owner.job("DELETE", path + ("?backup=true" if name == "notes" else ""), timeout=600)
        owner.call("GET", site, want=404)
        for place in (f"/srv/stacks/{name}", f"/srv/sites/{name}", f"/etc/bulwarkcp/nginx/sites/{name}.conf", f"/var/lib/bulwarkcp-builds/{name}"):
            assert not pathlib.Path(place).exists(), f"{place} is left"
        users = pathlib.Path("/etc/passwd").read_text()
        assert not re.search(rf"^[bcs]_{name}:", users, re.M), f"a user of {name} is left"
    assert not owner.call("GET", "/container-apps"), owner.call("GET", "/container-apps")


ALL = [from_git, container, update_and_failures, go_back, backup_and_restore, own_dockerfile, from_image, without_a_pause, other_people, hostile_input, networks, delete]
sign_in()
for part in [p for p in ALL if p.__name__ in sys.argv[1:]] or ALL:
    started = time.time()
    part()
    print(f"ok  {part.__name__} ({time.time() - started:.0f} s)", flush=True)
