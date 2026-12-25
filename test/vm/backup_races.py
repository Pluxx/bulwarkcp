#!/usr/bin/env python3
"""A hostile site swaps folders for links to whatever its own snapshot must not contain, while restic walks through them.

Runs as root inside a disposable VM, next to fake_cloud.py, with agentcall in the PATH. RACES sets the number of rounds."""

import json
import os
import pathlib
import socket
import subprocess
import sys

import fake_cloud

SITE, VICTIM = "racea", "raceb"
APP = pathlib.Path(f"/srv/sites/{SITE}/app")
BACKUPS = "/var/lib/bulwarkcp-backups"
SECRET = "fake-client-secret"
# Folder that the link leads to, and what the site would like to find there.
WANTED = [
    (f"{BACKUPS}/races/zip", f"{VICTIM}/{{zip}}"),
    (f"{BACKUPS}/.zip/races", f"{VICTIM}/{{zip}}"),
    (f"{BACKUPS}/.outbox", f"{VICTIM}/{{zip}}"),
    ("/run/bulwarkcp-rclone", "rclone.conf"),
    ("/run", "bulwarkcp-rclone/rclone.conf"),
    ("/proc", "self/environ"),
    ("/proc/1", "environ"),
    ("/etc/bulwarkcp", "panel.key"),
]
COPIES = 400  # of each

# "here" holds folders with harmless files, "there" links with the same names. One exchange turns all of them around, many thousand times a
# second: restic also looks at a file first and opens it afterwards, and refuses other file systems only in the first step.
SWAP = """
import ctypes
swap = ctypes.CDLL(None).renameat2
while True:
    swap(-100, b"here", -100, b"there", 2)  # RENAME_EXCHANGE
"""


def agent(op, **data):
    done = subprocess.run(["agentcall", op, json.dumps(data)], stdin=subprocess.DEVNULL, capture_output=True, text=True)
    assert done.returncode == 0, (op, done.stderr[-2000:])
    return json.loads(done.stdout)


def fixture(call):
    subprocess.run(["bash", "-ec", f"source {pathlib.Path(__file__).parent}/fixture.sh; {call}"], check=True)


def lay_traps(zip_name):
    big = APP / "race/here/0"  # sorted first, so that a while passes between the listing and what follows
    big.parent.mkdir(parents=True)
    big.write_bytes(os.urandom(64 << 20))
    (APP / "race/there").mkdir()
    os.link(big, APP / "race/there/0")
    for kind, (folder, file) in enumerate(WANTED, start=1):
        for i in range(COPIES):
            own = APP / "race/here" / f"{kind}-{i:03}" / file.format(zip=zip_name)
            own.parent.mkdir(parents=True)
            own.write_text("own\n")
            (APP / "race/there" / f"{kind}-{i:03}").symlink_to(folder)
    subprocess.run(["chown", "-Rh", f"s_{SITE}:s_{SITE}", str(APP)], check=True)


def found(snapshot):
    """What the site reads in a copy of its own backup."""
    copy = APP / f".restore-{snapshot[:8]}"
    for file in (copy / "app/race").rglob("*"):
        if not file.is_symlink() and file.is_file() and file.name != "0" and file.read_bytes() != b"own\n":
            yield str(file.relative_to(copy)), file.read_bytes()[:60]


def attack(name, target):
    leaks = {}
    for _ in range(int(os.environ.get("RACES", "4"))):
        os.utime(APP / "race/here/0")  # restic reads it again
        swap = subprocess.Popen(["setpriv", f"--reuid=s_{SITE}", f"--regid=s_{SITE}", "--clear-groups", "python3", "-c", SWAP], cwd=APP / "race")
        try:
            taken = agent("backup.run", site=SITE, keep_daily=7, keep_weekly=0, keep_monthly=0, keep_all=False, **target)
        finally:
            assert swap.poll() is None, "the attack did not run"
            swap.kill()
            swap.wait()
        agent("backup.restore", site=SITE, snapshot=taken["snapshot"], in_place=False, **target)
        leaks |= dict(found(taken["snapshot"]))
        subprocess.run(["rm", "-rf", str(APP / f".restore-{taken['snapshot'][:8]}")], check=True)
    kinds = {file.split("/")[3].split("-")[0]: (file, start) for file, start in leaks.items()}
    print(f"{name}: {len(leaks)} foreign files in the backup", *kinds.values(), sep="\n  ", flush=True)
    return leaks


def oversized(target):
    """The storage sends far more than the backup had. No disk may fill up with it."""
    pathlib.Path(f"/srv/sites/{VICTIM}/app/large").write_bytes(os.urandom(3 << 20))
    name = agent("backup.zip", site=VICTIM)["name"]
    agent("backup.zip_store", site=VICTIM, name=name, **target)
    agent("backup.zip_drop", site=VICTIM)
    request = {"site": VICTIM, "name": name, "size": 1000, "sha256": "ab" * 32, "in_place": False, **target}
    done = subprocess.run(["agentcall", "backup.zip_restore", json.dumps(request)], stdin=subprocess.DEVNULL, capture_output=True, text=True)
    assert done.returncode and "file too large" in done.stderr, done.stderr[-2000:]
    assert not os.path.exists(f"{BACKUPS}/.outbox/{VICTIM}"), "the part stays"


def main():
    assert socket.gethostname().startswith("bcp-"), "only for the test VMs"
    subprocess.run(["rm", "-rf", f"{BACKUPS}/races", f"{BACKUPS}/.zip/races"], check=True)
    for site in (SITE, VICTIM):
        fixture(f"remove_site {site}; make_site {site}")
    for program in ("restic", "rclone"):
        agent("component.install", component=program)
    secret = pathlib.Path(f"/srv/sites/{VICTIM}/app/secret")
    secret.write_text("of the victim\n")
    stored = agent("backup.zip", site=VICTIM)["name"]
    agent("backup.zip_store", site=VICTIM, repository="local:races", name=stored)
    lay_traps(stored)

    leaks = attack("local target", {"repository": "local:races", "password": "password of races"})
    agent("backup.zip_drop", site=VICTIM)

    cloud = fake_cloud.FakeCloud()
    cloud.start()
    try:
        token = cloud.new_token() | {"expiry": "2020-01-01T00:00:00Z"}
        del token["expires_in"]
        account = {"client_id": "123-abc", "client_secret": SECRET, "token": json.dumps(token)}
        target = {"repository": "gdrive:races", "password": "password of races", "cloud": [account]}
        leaks |= attack("cloud target", target)
        oversized({"repository": target["repository"], "cloud": target["cloud"]})
        assert not cloud.problems, cloud.problems
    finally:
        cloud.stop()
        for site in (SITE, VICTIM):
            fixture(f"remove_site {site}")
        subprocess.run(["rm", "-rf", f"{BACKUPS}/races", f"{BACKUPS}/.zip/races"], check=True)
    if leaks:
        sys.exit("FAIL")
    print("backup races: OK")


main()
