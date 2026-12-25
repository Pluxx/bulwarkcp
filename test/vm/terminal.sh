#!/usr/bin/env bash
# The agent gives a site only terminals that the panel itself opened. Run as root in the VM: bash /tmp/terminal.sh
set -euo pipefail
cd "$(dirname "$0")"
. ./fixture.sh
site=termtest
cleanup() { [[ -z ${holder:-} ]] || kill "$holder" 2>/dev/null || true; rm -f /etc/bulwarkcp/env/$site.env; remove_site $site; }
trap cleanup EXIT
make_site $site
echo "{\"name\":\"$site\",\"kind\":\"static\"}" >/etc/bulwarkcp/sites/$site.json

# hold <user>: opens a pseudo-terminal as this user and prints its number.
hold() {
    setpriv --reuid="$1" --regid="$1" --clear-groups python3 -uc '
import os, pty, sys, time
main, other = pty.openpty()
print(os.ttyname(other).rsplit("/", 1)[1])
os.close(other)
while True:
    try: sys.stderr.write(os.read(main, 4096).decode(errors="replace"))
    except OSError: time.sleep(0.1)' >/tmp/held 2>/tmp/screen &
    holder=$!
    for _ in {1..50}; do [[ -s /tmp/held ]] && break; sleep 0.1; done
    number=$(</tmp/held)
}

hold root
refused invalid site.terminal "{\"name\":\"$site\",\"terminal\":$number}"
kill "$holder"; : >/tmp/held
hold "s_$site"
refused invalid site.terminal "{\"name\":\"$site\",\"terminal\":$number}"
kill "$holder"; : >/tmp/held
refused not_found site.terminal "{\"name\":\"$site\",\"terminal\":99999}"
refused invalid site.terminal "{\"name\":\"$site\",\"terminal\":-1}"
refused not_found site.terminal "{\"name\":\"nosuchsite\",\"terminal\":0}"

# Variables of the site must not lead the shell to files that the website can write.
install -d -m 0700 /etc/bulwarkcp/env
printf 'PATH="/srv/sites/%s/tmp"\nTMPDIR="/srv/sites/%s/tmp"\nBASH_ENV="/srv/sites/%s/tmp/planted"\n' $site $site $site >/etc/bulwarkcp/env/$site.env
echo 'touch /srv/sites/'$site'/tmp/ran' >/srv/sites/$site/tmp/planted

hold bulwarkcp
agent site.terminal "{\"name\":\"$site\",\"terminal\":$number}" >/dev/null
sleep 1
grep -q "$site" /tmp/screen || fail "no prompt: $(</tmp/screen)"
[[ $(pgrep -cu "s_$site" -x bash) == 1 ]] || fail "the shell does not run as the site user"
[[ $(stat -c %U "/dev/pts/$number") == "s_$site" ]] || fail "the terminal does not belong to the site"
[[ ! -e /srv/sites/$site/tmp/ran ]] || fail "a planted file ran"
[[ -z $(find /srv/sites/$site/tmp -mindepth 1 -type d) ]] || fail "the home of the shell is in the site's folder"
unit=$(systemctl list-units --plain --no-legend 'bulwarkcp-terminal-*' | cut -d' ' -f1)
[[ $(systemctl show -p Slice --value "$unit") == "bulwarkcpsite-$site.slice" ]] || fail "the shell is outside the limits of the site"
agent site.terminal_end "{\"terminal\":$number}" >/dev/null
agent site.terminal_end "{\"terminal\":$number}" >/dev/null || fail "ending twice is no error"
for _ in {1..60}; do pgrep -u "s_$site" >/dev/null || break; sleep 0.1; done
! pgrep -u "s_$site" || fail "the shell runs on without its terminal"
echo "terminal: OK"
