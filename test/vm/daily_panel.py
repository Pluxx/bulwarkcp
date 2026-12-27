"""The daily tools through the panel's API: errors, slow queries and pages, log search, domain check, repair and, with --docker,
an update of images with the backup before it. After test/vm/run: python3 /root/daily_panel.py [--docker]"""

import pathlib
import socket
import sys

if not socket.gethostname().startswith("bcp-"):
    raise SystemExit("only for the test VMs")

source = pathlib.Path("/root/scenario.py").read_text()
exec(source[: source.index("\n@step\n")])  # the browser and its helpers, without the steps


def sign_in():
    owner.call("GET", "/session")
    owner.call("POST", "/login", {"email": "owner@example.com", "password": PASSWORD})
    owner.call("POST", "/login/totp", {"code": totp(pathlib.Path("/root/totp").read_text())})


def php_site():
    return next(s for s in owner.call("GET", "/sites") if s["name"] == "alpha")


def errors():
    site = php_site()
    path = f"/sites/{site['id']}/errors"
    owner.job("PUT", "/features/errors", {"enabled": True})
    owner.job("POST", path)  # what was there before the overview is no news
    file = pathlib.Path("/srv/sites/alpha/app/public/daily.php")
    word = "run" + "".join(chr(97 + int(d)) for d in str(int(time.time())))  # another error in every run
    file.write_text(f"<?php throw new RuntimeException('{word} no order 4711 for jane.doe@example.com');")
    try:
        for _ in range(3):
            visit("alpha.test", "/daily.php", scheme="https")
        time.sleep(2)  # the second that is still running is left for the next look
        owner.job("POST", path)
        found = [e for e in owner.call("GET", path)["errors"] if word in e["message"]]
        assert len(found) == 1 and found[0]["count"] == 3 and found[0]["level"] == "fatal" and "daily.php" in found[0]["place"], found
        assert "jane" not in json.dumps(found) and "4711" not in found[0]["message"], found
        alerts = [a for a in owner.call("GET", "/alerts") if "new error" in a["title"]]
        assert alerts and "jane" not in json.dumps(alerts), alerts
        owner.call("PUT", f"{path}/{found[0]['id']}", {"state": "done"})
        visit("alpha.test", "/daily.php", scheme="https")
        time.sleep(2)  # the second that is still running is left for the next look
        owner.job("POST", path)
        assert next(e for e in owner.call("GET", path)["errors"] if e["id"] == found[0]["id"])["state"] == "open", "a done error that returns stays done"
    finally:
        file.unlink()
    owner.job("PUT", "/features/errors", {"enabled": False})
    owner.call("GET", path, want=403)


def slow():
    owner.call("PUT", "/databases/slow", {"engine": "mariadb", "minutes": 1, "slower_ms": 100})
    sh("mariadb", "-e", "SELECT SLEEP(0.4), 'secret-value'")
    report = owner.call("GET", "/databases/slow?engine=mariadb")
    assert report["until"] and "secret-value" not in json.dumps(report), report
    owner.call("PUT", "/databases/slow", {"engine": "mariadb", "minutes": 0, "slower_ms": 100})
    assert owner.call("GET", "/databases/slow?engine=mariadb")["until"] == 0

    path = f"/sites/{php_site()['id']}"
    visit("alpha.test", "/?find-me=1", scheme="https")
    lines = owner.call("GET", f"{path}/logs?log=access&lines=50&search=find-me")
    assert any("find-me" in line for line in lines["lines"]), lines
    owner.call("GET", f"{path}/slow-pages")
    assert owner.call("GET", f"{path}/domain-check"), "no answer about the domains"


def repair():
    vhost = pathlib.Path("/etc/bulwarkcp/nginx/sites/alpha.conf")
    before = vhost.read_text()
    owner.job("POST", "/repair", {"fix": False})
    clean = [f for f in owner.call("GET", "/repair")["findings"] if f["state"] == "open"]
    assert not clean, clean
    vhost.write_text(before + "# by hand\n")
    owner.job("POST", "/repair", {"fix": False})
    assert [f for f in owner.call("GET", "/repair")["findings"] if f["state"] == "open"], "a changed file isn't found"
    owner.job("POST", "/repair", {"fix": True})
    for _ in range(60):
        if vhost.read_text() == before:
            break
        time.sleep(1)
    assert vhost.read_text() == before, "the file is still changed"
    owner.call("POST", "/repair", {"fix": True}, want=409)


def image_update():
    owner.job("PUT", "/features/docker", {"enabled": True}, timeout=600)
    compose = "services:\n  web:\n    image: busybox:stable\n    command: sleep 1000000\n    stop_signal: SIGKILL\n    volumes: [data:/data]\nvolumes:\n  data:\n"
    limits = next(r for r in owner.call("GET", "/recipes") if r["id"] == "uptime-kuma")["limits"]
    owner.job("POST", "/stacks", {"name": "images", "compose": compose, "limits": limits, "ports": []}, timeout=900)
    stack = next(s["id"] for s in owner.call("GET", "/stacks") if s["name"] == "images")
    path = f"/stacks/{stack}"
    uid = sh("id", "-u", "c_images")

    def docker(*args):
        return sh("runuser", "-u", "c_images", "--", "env", "HOME=/srv/stacks/images", f"DOCKER_HOST=unix:///run/user/{uid}/docker.sock", "docker", *args)

    docker("pull", "-q", "busybox:1.35")
    docker("tag", "busybox:1.35", "busybox:stable")
    owner.job("POST", path + "/action", {"action": "start"}, timeout=600)  # replaces the container, unlike restart
    target = owner.call("POST", "/backup-targets", {"name": "Images", "repository": "local:images"})
    owner.call("PUT", path + "/backup-plan", {"target_id": target["id"], "hour": 3, "keep_daily": 7, "keep_weekly": 4, "keep_monthly": 6, "stop": True, "enabled": True})
    owner.job("POST", path + "/images")
    assert [i["state"] for i in owner.call("GET", path + "/images")["images"]] == ["newer"], owner.call("GET", path + "/images")
    assert next(s for s in owner.call("GET", "/stacks") if s["id"] == stack)["newer_images"]
    owner.job("POST", path + "/images/update", timeout=900)
    assert len(owner.call("GET", path + "/backups")) == 1, "no backup before the update"
    assert [i["state"] for i in owner.call("GET", path + "/images")["images"]] == ["current"], owner.call("GET", path + "/images")
    assert owner.call("GET", path)["state"] == "active"
    owner.job("DELETE", path)


sign_in()
for part in [errors, slow, repair] + ([image_update] if "--docker" in sys.argv else []):
    started = time.time()
    part()
    print(f"ok  {part.__name__} ({time.time() - started:.0f} s)", flush=True)
