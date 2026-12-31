#!/usr/bin/env bash
# What the running panel shows to others: the sandbox of its services, listening ports, headers and TLS versions, compared with the stored
# state below. A change that is meant changes the state, too. Runs as root inside a VM that test/vm/run or test/vm/upgrade has set up (it
# needs /root/scenario.py and /root/totp from there), and takes two minutes:
#   incus exec bcp-test-ram -- bash -s < test/vm/exposure.sh
[[ $(hostname) == bcp-* ]] || exit 1
set -euo pipefail
[[ -f /root/scenario.py && -f /root/totp ]] || { echo 'run test/vm/run first' >&2; exit 1; }

### Stored state

# "systemd-analyze security": 0 is closed, 10 is open. Measured on Ubuntu 24.04 with systemd 255. The first name that fits counts.
sandboxes='
bulwarkcp-api.service           1.6
bulwarkcp-worker.service        1.5
bulwarkcp-agent.service         2.8
bulwarkcp-update.service        2.0
bulwarkcp-restore.service       2.0
bulwarkcp-ldb.service           1.7
bulwarkcp-site-*.service        1.7
bulwarkcp-cron-*.service        1.8
bulwarkcp-idle.service          7.7
bulwarkcp-api-port.service      9.6
bulwarkcp-firewall.service      9.5
bulwarkcp-blocks.service        9.5
bulwarkcp-local-ports.service   9.5
bulwarkcp-vpn-rules.service     6.5
bulwarkcp-vpn.service           6.5
bulwarkcp-ssh-revert.service    9.6
'
# api-port only runs /usr/bin/true. The last ones load rules at the start of the server, bring up the VPN or undo a change, and end again.

# Protocol, address and port, programs that may hold it. "?" in front: may be missing, because systems differ.
ports='
tcp 0.0.0.0:22 systemd,sshd
tcp [::]:22 systemd,sshd
tcp 0.0.0.0:80 nginx
tcp [::]:80 nginx
tcp 0.0.0.0:443 nginx
tcp [::]:443 nginx
tcp 127.0.0.1:8443 bulwarkcp-api,systemd
tcp 127.0.0.1:3306 mariadbd
?udp 0.0.0.0:443 nginx
?udp [::]:443 nginx
?udp *:68 systemd-network,dhcpcd
?tcp 127.0.0.53:53 systemd-resolve
?tcp 127.0.0.54:53 systemd-resolve
?udp 127.0.0.53:53 systemd-resolve
?udp 127.0.0.54:53 systemd-resolve
?udp 127.0.0.1:323 chronyd
?udp [::1]:323 chronyd
'
# LDB: only the end of the SSH tunnel, or its own port once the panel has a name.
tunnel_port='tcp 127.0.0.1:844 nginx'
named_ports='tcp 0.0.0.0:844 nginx
tcp [::]:844 nginx'

# Of a page of the panel and of its API at https://panel.test. The panel can't be in a frame: frame-ancestors.
page_headers="
content-security-policy: default-src 'self'; script-src 'self'; style-src 'self'; manifest-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; require-trusted-types-for 'script'; trusted-types svelte-trusted-html bcp-worker bcp-push; form-action 'self' http://127.0.0.1:8444 http://panel.test:8444 https://panel.test:844
strict-transport-security: max-age=31536000
x-content-type-options: nosniff
referrer-policy: strict-origin
cross-origin-opener-policy: same-origin
cross-origin-resource-policy: same-origin
permissions-policy: camera=(), microphone=(), geolocation=()
"
api_headers='
strict-transport-security: max-age=31536000
x-content-type-options: nosniff
cache-control: no-store
'
tls_versions='tls1_2 tls1_3'

bad=0
wrong() { echo "FAIL  $*" >&2; bad=1; }

### Sandboxes
check_sandboxes() {
    local unit value most pattern limit
    while read -r unit _; do
        value=$(systemd-analyze security --no-pager "$unit" | sed -nE 's/^.*exposure level for .*: ([0-9.]+) .*/\1/p')
        most=''
        while read -r pattern limit; do
            # shellcheck disable=SC2053 # a pattern
            [[ ! $pattern || $unit != $pattern ]] || { most=$limit; break; }
        done <<<"$sandboxes"
        if [[ ! $value ]]; then wrong "$unit: systemd-analyze gives no value"
        elif [[ ! $most ]]; then wrong "$unit is new, with the value $value"
        elif awk "BEGIN {exit !($value > $most)}"; then wrong "$unit: $value, stored is $most; compare: systemd-analyze security $unit"
        else echo "ok    $unit $value"; fi
    done < <(systemctl list-unit-files --no-legend 'bulwarkcp*.service' | sort)
}

### Ports
listening() { # "tcp 0.0.0.0:80 nginx"; several programs with commas
    ss -Hltnup | awk '{
        rest = $0; names = ""; split("", seen)
        while (match(rest, /\("[^"]+"/)) {
            name = substr(rest, RSTART + 2, RLENGTH - 3); rest = substr(rest, RSTART + RLENGTH)
            if (!(name in seen)) names = names (names ? "," : "") name
            seen[name] = 1
        }
        sub(/%[^:]+/, "", $5); print $1, $5, names ? names : "unknown"}' | sort -u
}
check_ports() { # name of the state, stored ports
    local now protocol address programs program want pattern allowed found
    now=$(listening)
    while read -r protocol address programs; do
        found=''
        while read -r want pattern allowed; do
            pattern=${pattern//[/\\[} # an IPv6 address, not a set of characters
            # shellcheck disable=SC2053
            [[ ${want#\?} == "$protocol" && $address == $pattern ]] || continue
            found=1
            for program in ${programs//,/ }; do [[ ,$allowed, == *",$program,"* ]] || wrong "$1: $program listens on $protocol $address"; done
        done <<<"$2"
        [[ $found ]] || wrong "$1: $programs listens on $protocol $address, which is not expected"
    done <<<"$now"
    while read -r protocol address _; do
        [[ $protocol && $protocol != '?'* ]] || continue
        grep -qF "$protocol $address " <<<"$now" || wrong "$1: nothing listens on $protocol $address"
    done <<<"$2"
    echo "      $1: $(wc -l <<<"$now") ports"
}

### Address of the panel
panel_at() { # name, or nothing for none
    python3 - "$1" <<'PY'
import pathlib, sys, time
source = pathlib.Path("/root/scenario.py").read_text()
exec(source[: source.index("\n@step\n")])  # the browser and its helpers, without the steps
name = sys.argv[1]
owner.call("GET", "/session")
owner.call("POST", "/login", {"email": "owner@example.com", "password": PASSWORD})
time.sleep(31 - time.time() % 30)  # a code works once
owner.secret = pathlib.Path("/root/totp").read_text()
owner.call("POST", "/login/totp", {"code": totp(owner.secret)})
certificates = [c["id"] for c in owner.call("GET", "/certificates") if c["name"] == "exposure"]
if name and not certificates:
    owner.job("POST", "/certificates/upload", {"name": "exposure", "certificate_pem": open("/root/exposure.crt").read(), "key_pem": open("/root/exposure.key").read()})
owner.call("PUT", "/settings", owner.call("GET", "/settings") | {"hostname": name, "panel_ips": ["0.0.0.0/0"] if name else []})
PY
    local vhost=/etc/bulwarkcp/nginx/panel.conf
    for _ in {1..100}; do # a job does it, and ends all sessions
        [[ ${1:+set} != "$([[ ! -f $vhost ]] || echo set)" ]] || { sleep 2; return 0; }
        sleep 0.3
    done
    echo "the panel did not move to '$1'" >&2
    return 1
}
fetch() { curl -sk -m 10 --resolve panel.test:443:127.0.0.1 "$@"; }

check_headers() { # path, stored headers
    local got name line
    got=$(fetch -b /root/exposure.jar -o /dev/null -D - "https://panel.test$1" | tr -d '\r' | sed -E 's/^([^:]+):/\L\1:/')
    grep -qE '^HTTP/[0-9.]+ 200' <<<"$got" || { wrong "$1: $(head -n 1 <<<"$got")"; return; }
    while IFS= read -r line; do
        [[ $line ]] || continue
        name=${line%%:*}
        [[ $(grep "^$name:" <<<"$got") == "$line" ]] || wrong "$1: \"$(grep "^$name:" <<<"$got" || echo "no $name")\", stored is \"$line\""
    done <<<"$2"
    ! grep -E '^(server: .*[0-9]|x-powered-by:)' <<<"$got" || wrong "$1 tells versions"
    echo "      headers of $1 compared"
}

check_tls() { # port, on the address that others use: on 127.0.0.1, port 844 is the end of the SSH tunnel, without TLS
    local version works=() address
    address=$(ip -4 -o address show scope global | awk '{sub("/.*", "", $4); print $4; exit}')
    for version in tls1 tls1_1 tls1_2 tls1_3; do # SECLEVEL=0: otherwise the client refuses the old ones by itself
        ! openssl s_client -connect "$address:$1" -servername panel.test "-$version" -cipher 'ALL:@SECLEVEL=0' </dev/null 2>/dev/null | grep -qE '^ *(New, TLSv|Protocol *: TLSv).*' ||
            works+=("$version")
    done
    [[ ${works[*]} == "$tls_versions" ]] || wrong "port $1 speaks \"${works[*]}\", stored is \"$tls_versions\""
    echo "      port $1: ${works[*]}"
}

check_sandboxes
check_ports 'only on this server' "$ports$tunnel_port"

trap 'panel_at "" || true; rm -f /root/exposure.*' EXIT
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 30 -subj /CN=panel.test -addext subjectAltName=DNS:panel.test \
    -keyout /root/exposure.key -out /root/exposure.crt 2>/dev/null
panel_at panel.test
check_ports 'at a name' "$ports$named_ports"
address=$(bulwarkcp entrance | grep -oE 'https://panel\.test/[^[:space:]]+' || true)
[[ ! $address ]] || fetch -c /root/exposure.jar -o /dev/null "$address"
check_headers / "$page_headers"
check_headers /api/session "$api_headers"
check_tls 443
check_tls 844
((bad == 0)) || exit 1
echo 'exposure: OK'
