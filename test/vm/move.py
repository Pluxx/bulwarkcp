"""The parts of test/vm/move, inside the VM: "leave" on the old server, "crash" and "arrive" on the new one."""

import json
import os
import pathlib
import shutil
import signal
import socket
import sqlite3
import subprocess
import sys
import time

if not socket.gethostname().startswith("bcp-"):
    raise SystemExit("only for the test VMs")

source = pathlib.Path("/root/scenario.py").read_text()
exec(source[: source.index("\nonly = next(")])  # the scenarios as functions, without running them

NOTES = pathlib.Path("/root/move.json")
BACKUPS = "/var/lib/bulwarkcp-backups"
PANEL = f"{BACKUPS}/sites/panel"  # the panel's own repository, in the folder of the target that the sites use, too
# Not from the catalog: only a port that is open to everybody gets a firewall rule, and that of a website is behind nginx.
COMPOSE = """services:
  app:
    image: louislam/uptime-kuma:2.5.13@sha256:d4cc60d8f4f2b103425ae4206ddbb2f2cc8f01b3280c7b9f9b4f1a5dc9eb279e
    restart: unless-stopped
    mem_limit: 700m
    ports: ["13001:3001"]
    volumes: [data:/app/data]
volumes:
  data:
"""
TYPED = "a password that the owner typed"
RESTORE = pathlib.Path("/var/lib/bulwarkcp-restore")
PLAN = RESTORE / "plan.json"
UPDATE_PLAN = pathlib.Path("/var/lib/bulwarkcp-update/plan.json")
UNTOUCHED = pathlib.Path("/root/untouched")
KEEP = {"hour": 3, "keep_daily": 7, "keep_weekly": 4, "keep_monthly": 6, "enabled": True}


def target(name):
    return owner.call("POST", "/backup-targets", {"name": name, "repository": f"local:{name}"})


def know_sites():
    sites.update({x["name"]: x["id"] for x in owner.call("GET", "/sites")})


def leave():
    first_sign_in()
    php_site()
    certificate_and_https()
    files_and_database()
    cron_runs_as_the_site()
    owner.job("POST", "/sites", {"name": "bare", "certificate": False, "config": config("static", "bare.test")})
    owner.job("POST", "/sites", {"name": "asleep", "certificate": False, "config": config("static", "asleep.test")})
    know_sites()
    vault = target("sites")
    for name in ("alpha", "shop"):
        path = f"/sites/{sites[name]}"
        owner.call("PUT", path + "/backup-plan", KEEP | {"target_id": vault["id"]})
        owner.job("POST", path + "/backups")
    owner.job("POST", f"/sites/{sites['asleep']}/suspend")
    stack = os.environ.get("STACK") and leave_stack(vault)

    owner.call("POST", "/panel-backup/run", want=409)
    plan = KEEP | {"target_id": vault["id"]}
    made = owner.call("PUT", "/panel-backup", plan)["password"]
    assert "password" not in owner.call("PUT", "/panel-backup", plan) and made not in str(owner.call("GET", "/panel-backup"))
    owner.job("POST", "/panel-backup/run")
    owner.call("PUT", "/panel-backup", plan | {"enabled": False})
    owner.call("DELETE", f"/backup-targets/{vault['id']}", want=409)
    owner.call("PUT", "/panel-backup", plan)
    backups = owner.call("GET", "/panel-backup/snapshots")
    state = owner.call("GET", "/panel-backup")
    assert len(backups) == 1 and state["last_ok_at"] and state["stored_bytes"], (backups, state)
    assert not os.path.exists("/var/lib/bulwarkcp-panel-backup"), "the copy with the key stays"
    assert not opens(vault["password"]) and opens(made), "the password of the target opens the panel's backup"
    owner.call("PUT", "/panel-backup", plan | {"password": TYPED})
    assert not opens(made) and opens(TYPED), "the password didn't change"
    foreign_repository(plan)
    lock_of_another_server()
    killed_backup()
    # What was changed after the backup is gone afterwards.
    write("shop", "public/later.php", "<?php echo 'later';")
    NOTES.write_text(json.dumps({
        "sites": vault["password"], "panel": TYPED, "secret": owner.secret, "stack": stack, "snapshot": backups[-1]["id"],
        "site_snapshot": owner.call("GET", f"/sites/{sites['shop']}/backups")[0]["id"], "key": sh("sha256sum", "/etc/bulwarkcp/panel.key"),
        "chain": sh("sha256sum", "/etc/bulwarkcp/certs/alpha/key.pem"), "visits": int(visit("shop.test")[0].split()[1]),
    }))
    sh("tar", "-cf", "/root/luggage.tar", "-C", "/", "root/move.json", BACKUPS[1:])


def restic(password, *arguments, repository=PANEL, **more):
    return subprocess.run(["restic", "-r", repository, *arguments], env=os.environ | {"RESTIC_PASSWORD": password, "HOME": "/root"}, capture_output=True, text=True, **more)


def opens(password):
    return restic(password, "cat", "config", "--no-lock").returncode == 0


def hosts():
    return sorted(s["hostname"] for s in json.loads(restic(TYPED, "snapshots", "--json", "--no-lock").stdout))


def foreign_repository(plan):
    """Somebody who knows the target was there first."""
    other = target("other")
    os.makedirs(f"{BACKUPS}/other", 0o700)
    restic("somebody else", "init", repository=f"{BACKUPS}/other/panel", check=True)
    owner.call("PUT", "/panel-backup", plan | {"target_id": other["id"]})
    job = owner.call("POST", "/panel-backup/run")["job_id"]
    until(lambda: owner.call("GET", f"/jobs/{job}")["job"]["state"] == "failed", 90)
    error = owner.call("GET", f"/jobs/{job}")["job"]["error"]
    assert "somebody else's repository" in error, error
    owner.call("PUT", "/panel-backup", plan | {"target_id": other["id"], "password": "one more password"}, want=409)
    owner.call("PUT", "/panel-backup", plan)
    owner.job("POST", "/panel-backup/run")


def lock_of_another_server():
    """One of the same name whose process has no number here. Only after half an hour nobody can be behind it any more."""
    run = subprocess.Popen(["restic", "-r", PANEL, "backup", "--stdin", "--tag", "x"], env=os.environ | {"RESTIC_PASSWORD": TYPED, "HOME": "/root"}, stdin=subprocess.PIPE, stdout=subprocess.DEVNULL)
    until(lambda: any(len(name) == 64 for name in os.listdir(f"{PANEL}/locks")), 30)  # restic writes it under a longer name first
    run.kill()
    run.wait()
    lock = [name for name in os.listdir(f"{PANEL}/locks") if len(name) == 64]
    job = owner.call("POST", "/panel-backup/run")["job_id"]
    until(lambda: "bulwarkcp" in hosts() and "Another process uses" in str(owner.call("GET", f"/jobs/{job}")), 60)
    time.sleep(8)
    assert lock[0] in os.listdir(f"{PANEL}/locks"), "the lock of another server is gone"
    os.remove(f"{PANEL}/locks/{lock[0]}")
    until(lambda: owner.call("GET", f"/jobs/{job}")["job"]["state"] == "done", 120)


def leave_stack(vault):
    owner.job("PUT", "/features/docker", {"enabled": True}, timeout=600)
    owner.job("POST", "/stacks", {"name": "saved", "compose": COMPOSE, "limits": {"memory_mb": 768, "cpu_percent": 100, "tasks": 256},
        "ports": [{"port": 13001, "container_port": 3001, "protocol": "tcp", "open": True, "http": False}]}, timeout=900)
    stack = next(s["id"] for s in owner.call("GET", "/stacks") if s["name"] == "saved")
    until(lambda: answers(13001), 300)
    assert stack_ports() == {1}, "the stack has no firewall rule"
    data = stack_data("saved", "")
    uid = os.stat(data).st_uid
    pathlib.Path(data, "kept.txt").write_text("before")
    os.chown(f"{data}/kept.txt", uid, uid)
    owner.call("PUT", f"/stacks/{stack}/backup-plan", KEEP | {"target_id": vault["id"], "stop": True})
    owner.job("POST", f"/stacks/{stack}/backups")
    return owner.call("GET", f"/stacks/{stack}")["ports"][0]["port"]


def killed_backup():
    """A killed agent must not leave the key lying around."""
    job = owner.call("POST", "/panel-backup/run")["job_id"]
    until(lambda: os.path.exists("/var/lib/bulwarkcp-panel-backup/etc/panel.key"), 20)
    sh("systemctl", "kill", "--kill-whom=main", "-s", "KILL", "bulwarkcp-agent")
    until(lambda: owner.call("GET", f"/jobs/{job}")["job"]["state"] == "failed", 90)
    until(lambda: not os.path.exists("/var/lib/bulwarkcp-panel-backup"), 30)
    assert [a for a in owner.call("GET", "/alerts?open=true") if "backup of the panel" in a["title"]], "no alert"
    owner.job("POST", "/panel-backup/run")
    assert not [a for a in owner.call("GET", "/alerts?open=true") if "backup of the panel" in a["title"]], "the alert stays"


def restore(*options, answer, want=0, yes=True):
    run = subprocess.run(["bulwarkcp", "restore-panel", *(["--yes"] if yes else []), *options], input=answer + "\n", capture_output=True, text=True, timeout=300)
    said = run.stdout + run.stderr
    assert run.returncode == want and answer not in said, (options, run.returncode, said)
    return said


def stand():
    """The panel of this server: it must be untouched after everything that fails."""
    rows = sh("sha256sum", "/etc/bulwarkcp/panel.key") + sh("bulwarkcp", "features")
    left = [p.name for p in pathlib.Path("/var/lib/bulwarkcp-restore").rglob("*") if p.is_file() and p.name not in ("lock", "result.json")]
    assert Browser().call("GET", "/session")["state"] == "setup" and not left, left
    return rows


def says(text, *options, **more):
    said = restore(*options, want=1, **more)
    assert text in said, (text, said)


def cut_off(what, *options):
    """Runs a restore, calls what() during the exchange and returns the messages."""
    run = subprocess.Popen(["bulwarkcp", "restore-panel", "--yes", "--repository", "local:sites", *options], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    run.stdin.write(notes["panel"] + "\n")
    run.stdin.close()
    what(run)
    run.wait(300)
    return run.returncode, run.stdout.read()


def kill_the_exchange(_):
    until(lambda: PLAN.exists() and json.loads(PLAN.read_text())["kept"], 120)
    sh("systemctl", "kill", "--kill-whom=main", "-s", "KILL", "bulwarkcp-restore")


def restart_the_server(_):
    until(lambda: PLAN.exists() and json.loads(PLAN.read_text())["kept"], 120)
    os.sync()
    pathlib.Path("/proc/sysrq-trigger").write_text("b")
    time.sleep(60)


def begin_an_update(_):
    until((RESTORE / "new").exists, 120)
    UPDATE_PLAN.parent.mkdir(mode=0o755, exist_ok=True)  # the panel's user reads the plan, too
    UPDATE_PLAN.write_text('{"step": "prepare"}')
    shutil.chown(UPDATE_PLAN, "root", "bulwarkcp")


def crash():
    global notes
    sh("tar", "-xf", "/root/luggage.tar", "-C", "/")
    notes = json.loads(NOTES.read_text())
    UNTOUCHED.write_text(stand())
    cut_off(restart_the_server)


def interrupt_the_fetch(run):
    until(lambda: os.path.exists("/var/lib/bulwarkcp-restore/new"), 120)
    run.send_signal(signal.SIGINT)


def arrive():
    global notes
    notes = json.loads(NOTES.read_text())
    fresh = UNTOUCHED.read_text()
    until(lambda: not PLAN.exists() and (RESTORE / "result.json").exists(), 90)
    until(lambda: sh("systemctl", "is-active", "bulwarkcp-api", "bulwarkcp-worker").split() == ["active"] * 2, 60)
    result = json.loads((RESTORE / "result.json").read_text())
    assert result["outcome"] == "rolled_back" and stand() == fresh, result
    print("    after a restart in the middle, the panel is as before")
    says("doesn't open", "--repository", "local:sites", answer="wrong password")
    says("doesn't open", "--repository", "local:sites", answer=notes["sites"])
    says("no folder", "--repository", "local:elsewhere", answer=notes["panel"])
    says("Those of sites", "--repository", "local:sites", "--snapshot", notes["site_snapshot"][:12], answer=notes["panel"])
    says("--yes", "--repository", "local:sites", answer=notes["panel"], yes=False)
    says("Google Drive", "--repository", "gdrive:x", answer=notes["panel"])
    assert stand() == fresh
    code, said = cut_off(interrupt_the_fetch)
    assert code == 1 and "nothing was changed" in said and stand() == fresh, said
    code, said = cut_off(begin_an_update)
    UPDATE_PLAN.unlink()
    assert code == 1 and "Update of BulwarkCP" in said and stand() == fresh, said
    code, said = cut_off(kill_the_exchange)
    assert code == 1 and "as before" in said and stand() == fresh, said
    print("    refused, cancelled and killed: the panel stayed as it was")

    begin = time.time()
    said = restore("--repository", "local:sites", answer=notes["panel"])
    assert "The panel is back" in said, said
    print(f"    restored in {time.time() - begin:.1f} s")
    assert sh("sha256sum", "/etc/bulwarkcp/panel.key") == notes["key"]
    assert (os.stat("/etc/bulwarkcp/panel.key").st_mode & 0o777, os.stat("/etc/bulwarkcp/panel.key").st_uid) == (0o600, 0)
    assert sh("stat", "-c", "%U %a", "/var/lib/bulwarkcp/panel.db") == "bulwarkcp 600"
    says("already has sites", "--repository", "local:sites", answer=notes["panel"])
    code, said = cut_off(interrupt_the_fetch, "--replace")  # it must not cost the way back of the one before
    assert code == 1 and "nothing was changed" in said, said
    sh("bulwarkcp", "restore-panel", "--undo", "--yes")
    assert stand() == fresh
    restore("--repository", "local:sites", answer=notes["panel"])
    sign_in_again()
    rebuild()
    look_around()


def sign_in_again():
    owner.secret = notes["secret"]
    until(lambda: int(time.time()) % 30 < 20)  # not a code that ends right now
    owner.call("GET", "/session")
    owner.call("POST", "/login", {"email": "owner@example.com", "password": PASSWORD})
    owner.call("POST", "/login/totp", {"code": totp(owner.secret)})
    assert owner.call("GET", "/session")["state"] == "full"
    know_sites()


def items():
    return {f"{i['kind']} {i['name']}": (i["state"], i["error"]) for i in owner.call("GET", "/panel-rebuild")}


def rebuild():
    waiting = items()
    print("   ", ", ".join(waiting))
    assert {v[0] for v in waiting.values()} == {"waiting"} and "site shop" in waiting and "component mariadb" in waiting, waiting
    time.sleep(12)  # nothing starts by itself
    assert items() == waiting and not sh("ls", "/srv/sites")
    assert not notes["stack"] or stack_ports() == {0}, "a port is open before its stack is there"
    # The dumps can't be read: the site fails, the others go on.
    os.rename(f"{BACKUPS}/sites", f"{BACKUPS}/away")
    begin = time.time()
    job = owner.call("POST", "/panel-rebuild")["job_id"]
    owner.call("POST", "/panel-rebuild", want=409)
    owner.call("DELETE", "/panel-rebuild", want=409)
    until(lambda: owner.call("GET", f"/jobs/{job}")["job"]["state"] in ("done", "failed"), 1500)
    got = items()
    assert got["site shop"][0] == got["site alpha"][0] == "failed" and got["site bare"][0] == "skipped" and got["component mariadb"][0] == "done", got
    assert "/var/lib/bulwarkcp-backups/sites" in got["site shop"][1], got["site shop"]
    print(f"    first round {time.time() - begin:.0f} s; shop: {got['site shop'][1]}")
    os.rename(f"{BACKUPS}/away", f"{BACKUPS}/sites")
    begin = time.time()
    owner.job("POST", "/panel-rebuild", timeout=1500)
    got = items()
    assert {v[0] for v in got.values()} == {"done", "skipped"} and got["site shop"] == ("done", ""), got
    print(f"    second round {time.time() - begin:.0f} s; {got}")


def stored(query):
    with sqlite3.connect("file:/var/lib/bulwarkcp/panel.db?mode=ro", uri=True) as db:
        return db.execute(query).fetchall()


def stack_ports():
    return {row[0] for row in stored("SELECT enabled FROM firewall_rules WHERE stack_id IS NOT NULL")}


def share_the_target():
    """The panel that this one comes from may still run. Neither may delete the backups of the other."""
    here = stored("SELECT value FROM settings WHERE key = 'backup_host'")[0][0]
    for host in ("bulwarkcp", here):
        for day in ("2025-01-01", "2025-01-02"):
            restic(TYPED, "backup", "--tag", "panel", "--host", host, "--time", f"{day} 03:00:00", "/etc/hostname", check=True)
    before = hosts()
    owner.call("PUT", "/panel-backup", KEEP | {"target_id": owner.call("GET", "/panel-backup")["plan"]["target_id"], "keep_daily": 1, "keep_weekly": 0, "keep_monthly": 0})
    owner.job("POST", "/panel-backup/run")
    after = hosts()
    assert here != "bulwarkcp" and after.count("bulwarkcp") == before.count("bulwarkcp") and after.count(here) == 1, (before, after)
    assert len(owner.call("GET", "/panel-backup/snapshots")) == len(after)
    says("more than one panel", "--replace", "--repository", "local:sites", answer=notes["panel"])
    said = restore("--replace", "--repository", "local:sites", "--snapshot", notes["snapshot"][:12], answer=notes["panel"])
    assert "alpha, asleep, bare, shop" in said, said
    sh("bulwarkcp", "restore-panel", "--undo", "--yes")
    owner.call("GET", "/sites")


def look_around():
    assert visit("alpha.test", scheme="https")[1] == "200" and sh("sha256sum", "/etc/bulwarkcp/certs/alpha/key.pem") == notes["chain"]
    assert visit("shop.test", "/env.php") == ["hello $HOME 'x' \"y\"", "200"], visit("shop.test", "/env.php")
    assert visit("shop.test")[0] == f"visits {notes['visits']}", (notes["visits"], visit("shop.test"))
    assert visit("shop.test", "/later.php")[1] == "404" and visit("asleep.test")[1] != "200" and visit("bare.test")[1] in ("200", "403", "404")
    assert "bulwarkcp-cron-shop-" in sh("systemctl", "list-timers", "--all", "--no-legend"), "the scheduled command is missing"
    assert not [p for p in os.listdir("/srv/sites/shop/app") if p.startswith(".restore")], "the unpacked copy stays"
    assert {x["name"]: x["state"] for x in owner.call("GET", "/sites")} == {"alpha": "active", "shop": "active", "bare": "active", "asleep": "suspended"}
    owner.job("POST", f"/sites/{sites['shop']}/backups")  # the password of the repository came along
    share_the_target()
    if notes["stack"]:
        stack = owner.call("GET", "/stacks")[0]
        assert stack["state"] == "active", stack
        until(lambda: answers(notes["stack"]), 120)
        assert stack_ports() == {1}, "the port of the stack stays closed"
        assert pathlib.Path(stack_data("saved", ""), "kept.txt").read_text() == "before"
    owner.call("DELETE", "/panel-rebuild", want=204)
    assert owner.call("GET", "/panel-rebuild") == []
    journal = sh("journalctl", "-b", "-o", "cat")
    for name in ("sites", "panel"):
        assert notes[name] not in journal, f"the password of {name} is in the journal"
    actions = [e["action"] for e in owner.call("GET", "/audit")]
    assert "restore-panel" in actions, actions


{"leave": leave, "crash": crash, "arrive": arrive}[sys.argv[1]]()
print("ok   ", sys.argv[1])
