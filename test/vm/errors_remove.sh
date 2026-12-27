#!/usr/bin/env bash
# Removing the package ends recordings of slow queries. Runs as root inside a disposable VM, last: the package is gone afterwards.
set -euo pipefail
source "$(dirname "$0")/fixture.sh"
component mariadb mariadb
[[ -d /etc/postgresql ]] || agent component.install '{"component":"postgresql"}' >/dev/null
settings() {
    mariadb -N -e 'SELECT @@GLOBAL.slow_query_log, @@GLOBAL.long_query_time, @@GLOBAL.slow_query_log_file, @@GLOBAL.log_output'
    runuser -u postgres -- psql -X -Atc 'SHOW pg_stat_statements.track'
}
start() { agent db.slow_start "{\"engine\":\"$1\",\"minutes\":60,\"slower_ms\":100,\"restart\":true}" >/dev/null; }

start postgresql
agent db.slow_stop '{"engine":"postgresql"}' >/dev/null
before=$(settings)
start mariadb
start postgresql
[[ $(settings) != "$before" ]] || fail 'nothing is recorded'
apt-get remove -y -q bulwarkcp >/tmp/remove.log 2>&1 || fail "$(tail /tmp/remove.log)"
[[ $(settings) == "$before" ]] || fail "the settings stay: $(settings)"
[[ -z $(systemctl list-units --plain --no-legend 'bulwarkcp-slow-*') ]] || fail 'a unit goes on'
! grep -i 'slow' /tmp/remove.log || fail 'it reports a problem'
echo 'errors_remove: OK'
