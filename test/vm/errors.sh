#!/usr/bin/env bash
# Error overview, search in logs, slow pages and slow queries. Runs as root inside a disposable VM with the installed package:
#   incus exec bcp-t1 -- bash /root/vm/errors.sh        (with fixture.sh next to it)
# shellcheck disable=SC2016
set -euo pipefail
source "$(dirname "$0")/fixture.sh"

name=bcperrors
command -v jq >/dev/null || apt-get install -y -q jq curl >/dev/null
command -v nginx >/dev/null || fail 'install the package first'
php=$(find /etc/php -mindepth 2 -maxdepth 2 -name fpm -printf '%h\n' | sort -V | tail -1 | xargs -r basename)
[[ -n $php ]] || fail 'PHP is missing; install the package with --php=8.4'
component mariadb mariadb
[[ -d /etc/postgresql ]] || agent component.install '{"component":"postgresql"}' >/dev/null

site=$(jq -nc --arg name $name --arg php "$php" '{site: {name: $name, kind: "php", domains: [$name + ".test"], docroot: "public",
    php_version: $php, php: {memory_mb: 128, upload_mb: 16, max_execution_s: 30, max_children: 4, display_errors: false}, front_controller: false, port: 0,
    limits: {memory_mb: 512, cpu_percent: 200, tasks: 200}, https_redirect: false, hsts: false, maintenance: false, suspended: false, lock_code: false,
    rate_limit_rps: 0, hotlink_protection: false, memcached_mb: 0, redis_mb: 0}}')
home=/srv/sites/$name
cleanup() {
    local engine step
    for engine in mariadb postgresql; do
        agentcall db.slow_stop "{\"engine\":\"$engine\"}" </dev/null >/dev/null 2>&1 || true
        agentcall db.drop "{\"engine\":\"$engine\",\"name\":\"slowdb\",\"user\":\"slowuser\"}" </dev/null >/dev/null 2>&1 || true
    done
    for step in trash purge; do
        agentcall "site.$step" "{\"name\":\"$name\",\"trash_id\":\"20260101-aaaaaaaa\"}" </dev/null >/dev/null 2>&1 || true
    done
}
trap cleanup EXIT
cleanup
put() { runuser -u s_$name -- tee "$home/app/public/$1" >/dev/null; }
visit() { curl -s -o /dev/null -w '%{http_code}' --max-time 20 --resolve "$name.test:80:127.0.0.1" "http://$name.test$1"; }
errors() { agent site.errors "{\"name\":\"$name\",\"since\":$1}"; }
logs() { agent site.logs "{\"name\":\"$name\",\"since\":0,\"lines\":100,$1}"; }
equal() { [[ $2 == "$3" ]] || fail "$1: got '$2', want '$3'"; echo "ok    $1"; }

echo '== errors of PHP'
started=$(($(date +%s) - 1))
agent site.apply "$site" >/dev/null
put fatal.php <<<'<?php nothing_of_that_name();'
put exception.php <<<'<?php
throw new RuntimeException("no order 4711 of secret.person@example.com from 192.0.2.77");'
put notice.php <<<'<?php error_reporting(E_ALL); echo $missing; trigger_error("old", E_USER_DEPRECATED);'
put slow.php <<<'<?php usleep(400000); echo "ok";'
for _ in 1 2 3; do equal 'a fatal error' "$(visit /fatal.php)" 500; done
visit /exception.php >/dev/null
visit /notice.php >/dev/null
for i in $(seq 30); do visit "/wp-login-$i.php" >/dev/null; visit "/missing-$i.png" >/dev/null; done
sleep 1.5
found=$(errors "$started")
equal 'two errors, no noise' "$(jq '[.errors[] | select(.level == "fatal")] | length' <<<"$found")" 2
equal 'no errors for missing files' "$(jq '[.errors[] | select(.message | test("missing-|wp-login|Primary script"))] | length' <<<"$found")" 0
equal 'counted together' "$(jq '.errors[] | select(.message | test("nothing_of_that_name")) | .count' <<<"$found")" 3
equal 'where it is' "$(jq -r '.errors[] | select(.message | test("nothing_of_that_name")) | .place' <<<"$found")" app/public/fatal.php:1
if grep -qE '4711|secret\.person|192\.0\.2\.77' <<<"$found"; then fail "not masked: $found"; fi
echo 'ok    masked'
until=$(jq .until <<<"$found")
equal 'the next look finds nothing twice' "$(errors "$until" | jq '.errors | length')" 0
refused not_found site.errors '{"name":"nosuchsite","since":0}'

echo '== search'
equal 'by status' "$(logs '"log":"access","status":"5xx"' | jq '[.lines[] | select(test("/fatal.php"))] | length')" 3
equal 'only those' "$(logs '"log":"access","status":"5xx"' | jq '[.lines[] | select(test("missing-"))] | length')" 0
equal 'by text' "$(logs '"log":"access","search":"MISSING-7.PNG"' | jq '.lines | length')" 1
for _ in 1 2; do
    logrotate --force /etc/logrotate.d/bulwarkcp
    sleep 1.5 # the old processes of nginx still write into the old file
    visit / >/dev/null
done
[[ -f $home/logs/access.log.2.gz ]] || fail "no packed log: $(ls "$home/logs")"
equal 'in a rotated file' "$(logs '"log":"access","search":"missing-7.png"' | jq '.lines | length')" 1
equal 'nothing after the end' "$(logs "\"log\":\"access\",\"until\":$((started - 10))" | jq '.lines | length')" 0

echo '== a worker that fails'
runuser -u s_$name -- tee "$home/app/worker.php" >/dev/null <<<'<?php sleep(1); throw new LogicException("the queue is broken");'
agent site.apply "$(jq -c '.site.workers = [{name: "queue", command: ["php", "worker.php"], count: 1, memory_mb: 128, max_hours: 0}]' <<<"$site")" >/dev/null
for _ in $(seq 20); do
    worker=$(errors "$started" | jq -r '[.errors[] | select(.message | test("the queue is broken"))][0] | "\(.level) \(.place)"')
    [[ $worker == 'null null' ]] || break
    sleep 1
done
equal 'in the errors' "$worker" 'fatal app/worker.php:1'
[[ $(logs '"log":"app","search":"QUEUE is broken"' | jq '.lines | length') -gt 0 ]] || fail 'the search does not find the worker'
agent site.apply "$site" >/dev/null

echo '== slow pages'
for _ in 1 2 3; do visit '/slow.php?token=private' >/dev/null; done
slow=$(agent site.slow_pages "{\"name\":\"$name\",\"since\":$started}")
equal 'the slowest' "$(jq -r '.pages[0].path' <<<"$slow")" /slow.php
[[ $(jq '.pages[0].avg_ms' <<<"$slow") -ge 350 ]] || fail "too fast: $slow"
if grep -q private <<<"$slow"; then fail 'the query is in the report'; fi

password=PasswordOfSlow_1
query() { # engine, statement
    if [[ $1 == mariadb ]]; then
        MYSQL_PWD=$password mariadb --no-defaults -h 127.0.0.1 -u slowuser -N -e "$2" slowdb
    else
        PGPASSWORD=$password psql -X -h 127.0.0.1 -U slowuser -d slowdb -Atc "$2"
    fi >/dev/null
}
admin() { runuser -u postgres -- psql -X -q -Atc "$1"; }
settings() {
    if [[ $1 == mariadb ]]; then
        mariadb -N -e 'SELECT @@GLOBAL.slow_query_log, @@GLOBAL.long_query_time, @@GLOBAL.slow_query_log_file, @@GLOBAL.log_output'
    else
        admin 'SHOW pg_stat_statements.track'
    fi
}
report() { agent db.slow_report "{\"engine\":\"$1\"}"; }
# start <engine> <minutes> [true]: the last one allows a restart of the database server
start() { agent db.slow_start "{\"engine\":\"$1\",\"minutes\":$2,\"slower_ms\":100,\"restart\":${3:-false}}" >/dev/null; }
# over <engine>: waits until the recording has ended by itself
over() {
    local _
    for _ in $(seq 100); do
        [[ $(jq .until "/etc/bulwarkcp/slow-queries/$1.json") != 0 ]] || return 0
        sleep 1
    done
    fail "$1: the recording goes on"
}

agent_up() {
    systemctl "$1" bulwarkcp-agent.service
    for _ in $(seq 50); do agentcall db.slow_report '{"engine":"mariadb"}' </dev/null >/dev/null 2>&1 && return 0; sleep 0.2; done
    fail 'the agent does not answer'
}
# settled <engine>: the queries are deleted, and the unit is gone
settled() {
    local _
    for _ in $(seq 20); do
        if [[ $(jq 'has("dirty")' "/etc/bulwarkcp/slow-queries/$1.json") == false ]] && ! systemctl is-active --quiet "bulwarkcp-slow-$1.service"; then return 0; fi
        sleep 0.5
    done
    fail "$1: the unit goes on"
}

echo '== PostgreSQL loads its statistics'
confd=$(echo /etc/postgresql/*/main/conf.d) unit=$(systemctl list-units --plain --no-legend 'postgresql@*' | cut -d' ' -f1)
library=$(find /usr/lib/postgresql -name pg_stat_statements.so)
pid() { systemctl show -p MainPID --value "$unit"; }
memory() { # some time after a start
    admin 'SELECT 1' >/dev/null; sleep 2
    awk '$1 == "anon" || $1 == "shmem" {sum += $2} END {printf "%.1f MB", sum / 1048576}' "/sys/fs/cgroup$(systemctl show -p ControlGroup --value "$unit")/memory.stat"
}
rm -f "$confd"/91-bulwarkcp-slow.conf "$confd"/10-test.conf
admin 'ALTER SYSTEM RESET ALL'
echo "shared_preload_libraries = 'auto_explain'" >"$confd/10-test.conf"
systemctl restart "$unit"
without=$(memory)
old=$(pid)
equal 'it says that it needs a restart' "$(report postgresql | jq .needs_restart)" true
refused conflict db.slow_start '{"engine":"postgresql","minutes":5,"slower_ms":100,"restart":false}'
admin "ALTER SYSTEM SET shared_preload_libraries = 'auto_explain'"
refused conflict db.slow_start '{"engine":"postgresql","minutes":5,"slower_ms":100,"restart":true}'
admin 'ALTER SYSTEM RESET ALL'
loads() { admin 'SHOW shared_preload_libraries'; }
again='{"engine":"postgresql","minutes":5,"slower_ms":100,"restart":true}'
echo 'no_such_setting = 1' >>"$confd/10-test.conf"
refused conflict db.slow_start "$again"
sed -i '$d' "$confd/10-test.conf"
echo "shared_preload_libraries = 'auto_explain'" >"$confd/99-later.conf"
refused conflict db.slow_start "$again"
rm "$confd/99-later.conf"
echo "shared_buffers = '100MB'" >>"$confd/10-test.conf" # waits for a restart, which is no mistake
equal 'a refusal restarts nothing' "$(pid) $(find "$confd" -name '91-*' | wc -l)" "$old 0"
mv "$library" "$library.away"
if start postgresql 5 true 2>/tmp/start.err; then fail 'it recorded without the library'; fi
mv "$library.away" "$library"
equal 'it runs again after a start that failed' "$(loads) $(find "$confd" -name '91-*' | wc -l)" 'auto_explain 0'
start postgresql 5 true
equal 'with the library that was there' "$(loads)" auto_explain,pg_stat_statements
if grep -l shared_preload "$confd"/91-*; then fail 'the setting stays'; fi
query_config() { admin "SELECT setting FROM pg_file_settings WHERE name = 'shared_preload_libraries' ORDER BY seqno DESC LIMIT 1"; }
equal 'the next start of PostgreSQL loads only the others' "$(query_config)" auto_explain
agent db.slow_stop '{"engine":"postgresql"}' >/dev/null
equal 'no restart is needed any more' "$(report postgresql | jq .needs_restart)" false
settled postgresql
echo "      memory without it $without, with it $(memory)"
old=$(pid)

mariadb -e "SET GLOBAL long_query_time = 7.5"
for engine in mariadb postgresql; do
    echo "== slow queries of $engine"
    sleep=SLEEP; [[ $engine == mariadb ]] || sleep=pg_sleep
    agent db.create "{\"engine\":\"$engine\",\"name\":\"slowdb\",\"user\":\"slowuser\",\"password\":\"$password\"}" >/dev/null
    before=$(settings $engine)
    start $engine 60
    query $engine "SELECT $sleep(0.2), 'private-1'"
    query $engine "SELECT $sleep(0.3), 'private-2'"
    query $engine "SELECT 'fast'"
    agent db.slow_report "{\"engine\":\"$engine\"}" >/tmp/slow.json
    equal 'counted together' "$(jq -r '.queries[] | "\(.database) \(.count) \(.query)"' /tmp/slow.json)" "slowdb 2 SELECT $sleep(?), ?"
    if grep -q private /tmp/slow.json; then fail 'a value is in the report'; fi
    [[ $(jq .until /tmp/slow.json) -gt $(date +%s) ]] || fail 'the end is missing'

    echo '-- the agent restarts, and the unit that watches is gone'
    systemctl stop "bulwarkcp-slow-$engine.service"
    agent_up restart
    for _ in $(seq 20); do systemctl is-active --quiet "bulwarkcp-slow-$engine.service" && break; sleep 0.5; done
    systemctl is-active --quiet "bulwarkcp-slow-$engine.service" || fail 'nobody watches the recording'

    echo '-- stop'
    agent db.slow_stop "{\"engine\":\"$engine\"}" >/dev/null
    equal 'the settings are as before' "$(settings $engine)" "$before"
    equal 'the report stays' "$(report $engine | jq '.queries[0].count, .until' | xargs)" '2 0'
    settled $engine
    if [[ $engine == postgresql ]]; then
        equal 'nothing is left in the statistics' "$(admin "SELECT count(*) FROM bulwarkcp.pg_stat_statements WHERE query LIKE '%sleep%'")" 0
        if grep -q private /var/log/postgresql/*.log; then fail 'a value is in the log'; fi
    fi

    echo '-- it ends by itself without the agent'
    start $engine 1
    systemctl stop bulwarkcp-agent.service
    over $engine
    equal 'the settings are as before' "$(settings $engine)" "$before"
    agent_up start

    echo '-- and when its file gets too large'
    start $engine 60
    dir=$(jq -r .dir "/etc/bulwarkcp/slow-queries/$engine.json") file=$(jq -r .file "/etc/bulwarkcp/slow-queries/$engine.json")
    head -c 34M /dev/zero | tr '\0' 'x' | dd of="$dir/$file" conv=nocreat,notrunc oflag=append status=none
    over $engine
    equal 'the settings are as before' "$(settings $engine)" "$before"
    settled $engine
    if [[ -e $dir/$file && $(stat -c %s "$dir/$file") -gt 1000000 ]]; then fail 'the file stays'; fi
done

equal 'later recordings do not restart PostgreSQL' "$(pid)" "$old"

echo '== a flood of statements does not hide a slow one'
start postgresql 60
query postgresql "SELECT pg_sleep(0.3), 'rare'"
sleep 13
for i in $(seq 3000); do # they differ in their operators
    statement='SELECT 1'
    for bit in 1 2 4 8 16 32 64 128 256 512 1024 2048; do if ((i & bit)); then statement+=+1; else statement+=-1; fi; done
    echo "$statement;"
done >/tmp/flood.sql
PGPASSWORD=$password psql -X -q -h 127.0.0.1 -U slowuser -d slowdb -f /tmp/flood.sql >/dev/null
equal 'PostgreSQL has forgotten it' "$(admin "SELECT count(*) FROM bulwarkcp.pg_stat_statements WHERE query LIKE '%pg_sleep%'")" 0
equal 'the report has it' "$(report postgresql | jq -r '.queries[] | "\(.count) \(.query)"')" '1 SELECT pg_sleep(?), ?'

echo '== it cannot be switched off'
admin "ALTER SYSTEM SET pg_stat_statements.track = 'all'"
refused conflict db.slow_stop '{"engine":"postgresql"}'
admin 'ALTER SYSTEM RESET ALL'
admin 'SELECT pg_reload_conf()' >/dev/null
agent db.slow_stop '{"engine":"postgresql"}' >/dev/null
equal 'over when it can' "$(settings postgresql) $(report postgresql | jq .until)" 'none 0'
settled postgresql

echo '== nobody else reads the statistics'
start postgresql 60
for sql in 'SELECT * FROM pg_stat_statements' 'SELECT * FROM bulwarkcp.pg_stat_statements' 'CREATE EXTENSION pg_stat_statements' "SET pg_stat_statements.track = 'none'"; do
    if query postgresql "$sql" 2>/dev/null; then fail "a user may: $sql"; fi
done
if PGPASSWORD=$password psql -X -h 127.0.0.1 -U slowuser -d postgres -Atc 'SELECT 1' >/dev/null 2>&1; then fail 'a user gets into the database postgres'; fi
echo 'ok    a user of a database cannot'
# PostgreSQL keeps the text with its values when the entry was dropped while the query ran.
query postgresql "SELECT 'private-6', pg_sleep(3)" &
sleep 1
admin 'SELECT bulwarkcp.pg_stat_statements_reset()' >/dev/null
wait $!
report postgresql >/tmp/slow.json
[[ $(admin "SELECT count(*) FROM bulwarkcp.pg_stat_statements WHERE query LIKE '%private-6%'") == 1 ]] || echo '      (PostgreSQL has dropped the value itself)'
equal 'a value that PostgreSQL has kept' "$(jq -r '.queries[].query' /tmp/slow.json)" 'SELECT ?, pg_sleep(?)'
agent db.slow_stop '{"engine":"postgresql"}' >/dev/null

echo '== the database server restarts while it records'
start mariadb 60
systemctl restart mariadb
equal 'over for the panel' "$(report mariadb | jq .until)" 0
agent db.slow_stop '{"engine":"mariadb"}' >/dev/null
start postgresql 60
query postgresql 'SELECT pg_sleep(0.2), 1'
sleep 13
systemctl restart "$unit"
equal 'over, with what was found' "$(report postgresql | jq -c '[.until, .queries[0].count, .needs_restart]')" '[0,1,true]'
over postgresql
settled postgresql
equal 'nothing of it is left' "$(loads) $(find "$confd" -name '91-*' | wc -l) $(find /var/lib/postgresql -name 'pgss_query_texts.stat' | wc -l)" 'auto_explain 0 0'
equal 'the report stays' "$(report postgresql | jq '.queries[0].count')" 1
refused conflict db.slow_start '{"engine":"postgresql","minutes":5,"slower_ms":100,"restart":false}'
start postgresql 5 true
systemctl stop postgresql "$unit"
agent db.slow_stop '{"engine":"postgresql"}' >/dev/null
systemctl start postgresql "$unit"
equal 'over after a stop' "$(loads)" auto_explain

echo '== a crash during the restart'
runuser -u postgres -- tee "$confd/91-bulwarkcp-slow.conf" >/dev/null <<<$'#\nshared_preload_libraries = \'nosuch\''
systemctl restart "$unit" 2>/dev/null || true
agent_up restart
for _ in $(seq 40); do systemctl is-active --quiet "$unit" && break; sleep 0.5; done
equal 'the agent repairs it' "$(loads)" auto_explain
rm "$confd/10-test.conf"

refused invalid db.slow_start '{"engine":"mariadb","minutes":0,"slower_ms":100,"restart":false}'
refused invalid db.slow_start '{"engine":"mysql","minutes":5,"slower_ms":100,"restart":false}'
echo 'errors: OK'
