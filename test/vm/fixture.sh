# shellcheck shell=bash
# Sourced by the scenario scripts that run as root inside a disposable VM.
[[ $(hostname) == bcp-* ]] || { echo 'only for the test VMs' >&2; exit 1; }
fail() { echo "FAIL: $*" >&2; exit 1; }
agent() { agentcall "$1" "$2" </dev/null 2>/tmp/agentcall.log || { tail -n 8 /tmp/agentcall.log >&2; return 1; }; }
# refused <code> <op> <json>: the operation must fail with this error code.
refused() {
    local out
    if out=$(agentcall "$2" "$3" </dev/null 2>&1); then fail "$2 $3 was accepted"; fi
    grep -q "^error $1:" <<<"$out" || fail "$2 $3: expected $1, got: $out"
}
component() { command -v "$2" >/dev/null || agent component.install "{\"component\":\"$1\"}" >/dev/null; }

# A site by hand, as docs/contracts.md describes it.
make_site() {
    local home=/srv/sites/$1 user=s_$1
    id "$user" >/dev/null 2>&1 || useradd --system --user-group --home-dir "$home" --shell /usr/sbin/nologin "$user"
    install -d -m 0755 /srv/sites "$home" "$home/.bulwarkcp" /etc/bulwarkcp /etc/bulwarkcp/sites
    install -d -o "$user" -g "$user" -m 0750 "$home/app"
    install -d -o "$user" -g "$user" -m 0700 "$home/tmp" "$home/backups"
    install -d -o root -g "$user" -m 0750 "$home/logs"
}
remove_site() {
    userdel "s_$1" 2>/dev/null || true
    # also what the agent rendered: a vhost without its log folder stops nginx
    systemctl disable --now "bulwarkcp-site-$1.socket" "bulwarkcp-site-$1.service" >/dev/null 2>&1 || true
    rm -rf "/srv/sites/$1" "/etc/bulwarkcp/sites/$1.json" "/etc/bulwarkcp/nginx/sites/$1.conf" "/etc/bulwarkcp/php/$1.conf" \
        "/etc/bulwarkcp/certs/$1" "/etc/tmpfiles.d/bulwarkcp-site-$1.conf" "/etc/systemd/system/bulwarkcp-site-$1."* \
        "/etc/systemd/system/bulwarkcpsite-$1.slice"
}
