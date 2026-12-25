"""Restarts the test VM through the panel's API. Two calls on a VM that test/vm/run has set up, with a wait for the VM between them:
python3 /root/reboot.py before [--docker]; python3 /root/reboot.py after"""

import json
import pathlib
import socket
import subprocess
import sys
import time
import urllib.error

if not socket.gethostname().startswith("bcp-"):
    raise SystemExit("only for the test VMs")

source = pathlib.Path("/root/scenario.py").read_text()
exec(source[: source.index("\n@step\n")])  # the browser and its helpers, without the steps

NAME = socket.gethostname()
STATE = pathlib.Path("/root/reboot.json")


def boot_id():
    return pathlib.Path("/proc/sys/kernel/random/boot_id").read_text()


def sign_in():
    owner.call("GET", "/session")
    owner.call("POST", "/login", {"email": "owner@example.com", "password": PASSWORD})
    owner.call("POST", "/login/totp", {"code": totp(pathlib.Path("/root/totp").read_text())})


def planned():
    return owner.call("GET", "/system").get("reboot_at")


def plan(**body):
    return owner.call("POST", "/system/reboot", {"hostname": NAME} | body)["at"]


def before(docker):
    sign_in()
    owner.call("POST", "/system/reboot", {"hostname": "other"}, want=422)
    at = plan(hour=3)
    assert planned() == at and time.localtime(at).tm_hour == 3 and 0 < at - time.time() <= 25 * 3600, at
    show = sh("shutdown", "--show", check=False) or pathlib.Path("/run/systemd/shutdown/scheduled").read_text()
    print("   ", show.replace("\n", " "))
    owner.call("DELETE", "/system/reboot")
    owner.call("DELETE", "/system/reboot")  # nothing to cancel is fine
    assert planned() is None

    subprocess.run(["shutdown", "--poweroff", "+600"], check=True, capture_output=True)
    assert planned() is None, "a planned switch-off shows as a restart"
    owner.call("POST", "/system/reboot", {"hostname": NAME, "minutes": 60}, want=409)
    owner.call("DELETE", "/system/reboot", want=409)
    subprocess.run(["shutdown", "-c"], check=True, capture_output=True)

    state = {"boot": boot_id(), "docker": 0}
    if docker:
        owner.job("PUT", "/features/docker", {"enabled": True}, timeout=600)
        recipe = next(r for r in owner.call("GET", "/recipes") if r["id"] == "uptime-kuma")
        owner.job("POST", "/stacks", {"name": "kuma", "recipe": "uptime-kuma", "fields": {}, "limits": recipe["limits"], "ports": recipe["ports"]}, timeout=900)
        state["docker"] = owner.call("GET", f"/stacks/{owner.call('GET', '/stacks')[0]['id']}")["ports"][0]["port"]
    state["sites"] = {domain: visit(domain, scheme=scheme)[1] for domain, scheme in (("alpha.test", "https"), ("shop.test", "http"))}
    assert set(state["sites"].values()) == {"200"}, state["sites"]
    state["scheme"] = {"alpha.test": "https", "shop.test": "http"}
    state["at"] = plan(minutes=1)
    STATE.write_text(json.dumps(state))
    print("    restarts at", time.strftime("%H:%M:%S", time.localtime(state["at"])))


def after():
    state = json.loads(STATE.read_text())
    assert boot_id() != state["boot"], "the server did not restart"
    for _ in range(120):
        try:
            owner.call("GET", "/session")
            break
        except (OSError, urllib.error.URLError):
            time.sleep(1)
    sign_in()
    assert planned() is None
    for domain, code in state["sites"].items():
        got = visit(domain, scheme=state["scheme"][domain])
        assert got[1] == code == "200", (domain, got)
    if state["docker"]:
        for _ in range(90):
            if sh("curl", "-s", "-o", "/dev/null", "-w", "%{http_code}", f"http://127.0.0.1:{state['docker']}/", check=False) in ("200", "302"):
                break
            time.sleep(1)
        else:
            raise AssertionError("the Docker app did not come back")
    actions = [entry["action"] for entry in owner.call("GET", "/audit")]
    assert "ScheduleReboot" in actions and "CancelReboot" in actions, actions
    failed = sh("systemctl", "list-units", "--state=failed", "--plain", "--no-legend")
    print("    back after the restart; failed units:", failed or "none")


before("--docker" in sys.argv) if sys.argv[1:2] == ["before"] else after()
print("ok   ", *sys.argv[1:2])
