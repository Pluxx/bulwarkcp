#!/usr/bin/env bash
# A reboot during a recording of slow queries. Runs as root inside a disposable VM: once before the reboot and once after it.
set -euo pipefail
source "$(dirname "$0")/fixture.sh"
marker=/root/errors_reboot.boot
boot=$(cat /proc/sys/kernel/random/boot_id)
report() { agent db.slow_report '{"engine":"postgresql"}'; }
admin() { runuser -u postgres -- psql -X -q -Atc "$1"; }
[[ -d /etc/postgresql ]] || agent component.install '{"component":"postgresql"}' >/dev/null

if [[ ! -e $marker || $(<$marker) == "$boot" ]]; then
    agent db.create '{"engine":"postgresql","name":"rebootdb","user":"rebootuser","password":"PasswordOfReboot_1"}' >/dev/null
    agent db.slow_start '{"engine":"postgresql","minutes":60,"slower_ms":100,"restart":true}' >/dev/null
    PGPASSWORD=PasswordOfReboot_1 psql -X -h 127.0.0.1 -U rebootuser -d rebootdb -Atc 'SELECT pg_sleep(0.2)' >/dev/null
    sleep 13
    echo "$boot" >$marker
    echo 'errors_reboot: now reboot and run it again'
    exit 0
fi
rm $marker
for _ in $(seq 60); do admin 'SELECT 1' >/dev/null 2>&1 && report >/dev/null 2>&1 && break; sleep 1; done
[[ $(admin "SELECT count(*) FROM pg_settings WHERE name = 'shared_preload_libraries' AND setting LIKE '%pg_stat%'") == 0 ]] || fail 'the library is loaded again'
for _ in $(seq 60); do [[ $(jq .until /etc/bulwarkcp/slow-queries/postgresql.json) != 0 ]] || break; sleep 1; done
[[ $(report | jq -c '[.until, .needs_restart, .queries[0].count]') == '[0,true,1]' ]] || fail "$(report)"
agent db.drop '{"engine":"postgresql","name":"rebootdb","user":"rebootuser"}' >/dev/null
echo 'errors_reboot: OK'
