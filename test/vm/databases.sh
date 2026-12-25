#!/usr/bin/env bash
# Databases: isolation, passwords, dump and import, hostile dumps. Runs as root inside a disposable VM.
set -euo pipefail
source "$(dirname "$0")/fixture.sh"

component mariadb mariadb
[[ -d /etc/postgresql ]] || agent component.install '{"component":"postgresql"}' >/dev/null
command -v jq >/dev/null || apt-get install -y -q jq >/dev/null
make_site dba
make_site dbb
pw_a=PasswordOfUserA_1 pw_b=PasswordOfUserB_2

# sql <engine> <user> <password> <database> <statement>, over TCP like LDB
sql() {
    if [[ $1 == mariadb ]]; then
        MYSQL_PWD=$3 mariadb --no-defaults -h 127.0.0.1 -u "$2" -N -e "$5" "$4" 2>&1
    else
        PGPASSWORD=$3 psql -X -h 127.0.0.1 -U "$2" -d "$4" -Atc "$5" 2>&1
    fi
}
as_admin() {
    if [[ $1 == mariadb ]]; then mariadb -N -e "$2"; else runuser -u postgres -- psql -X -Atc "$2"; fi
}
# cannot <message> <sql arguments...>
cannot() { local message=$1; shift; if sql "$@" >/dev/null; then fail "$message"; fi; }
databases() { agent db.list "{\"engine\":\"$1\"}" | jq -r '.databases[].name' | sort; }
drop() { agent db.drop "{\"engine\":\"$1\",\"name\":\"$2\",\"user\":\"$3\"}" >/dev/null; }
create() { agent db.create "{\"engine\":\"$1\",\"name\":\"$2\",\"user\":\"$3\",\"password\":\"$4\"}" >/dev/null; }

for engine in mariadb postgresql; do
    echo "== $engine"
    e="\"engine\":\"$engine\""
    admin=root system=mysql
    [[ $engine == mariadb ]] || admin=postgres system=template1
    drop "$engine" shop_a user_a
    drop "$engine" shopxa user_b
    create "$engine" shop_a user_a $pw_a
    create "$engine" shopxa user_b $pw_b # a_b must not work as a wildcard for axb

    refused conflict db.create "{$e,\"name\":\"shop_a\",\"user\":\"other\",\"password\":\"$pw_a\"}"
    refused conflict db.create "{$e,\"name\":\"other\",\"user\":\"user_a\",\"password\":\"$pw_a\"}"
    [[ $(databases $engine) == "$(printf '%s\n' shop_a shopxa | sort)" ]] || fail "databases: $(databases $engine)"

    sql $engine user_a $pw_a shop_a "CREATE TABLE t (id int PRIMARY KEY, v text); INSERT INTO t VALUES (1, 'grüße'), (2, 'it''s')" >/dev/null
    cannot 'user_a opens the database of user_b' $engine user_a $pw_a shopxa 'SELECT 1'
    cannot 'user_b opens the database of user_a' $engine user_b $pw_b shop_a 'SELECT 1'
    cannot 'a wrong password works' $engine user_a wrong-password-1 shop_a 'SELECT 1'
    if [[ $engine == mariadb ]]; then
        [[ $(sql mariadb user_a $pw_a shop_a "SHOW DATABASES LIKE 'shop%'") == shop_a ]] || fail 'user_a sees other databases'
        cannot 'user_a reads mysql.user' mariadb user_a $pw_a shop_a 'SELECT User FROM mysql.user'
        runuser -u s_dba -- env MYSQL_PWD=$pw_a mariadb --no-defaults -u user_a -e 'SELECT 1' shop_a >/dev/null || fail 'no sign-in over the socket'
    else
        cannot 'user_a opens the postgres database' postgresql user_a $pw_a postgres 'SELECT 1'
    fi

    # Administrators and strangers are out of reach.
    refused denied db.password "{$e,\"user\":\"$admin\",\"password\":\"$pw_a\"}"
    refused denied db.drop "{$e,\"name\":\"shop_a\",\"user\":\"$admin\"}"
    refused denied db.drop "{$e,\"name\":\"$system\",\"user\":\"user_a\"}"
    refused conflict db.drop "{$e,\"name\":\"shop_a\",\"user\":\"user_b\"}"
    refused not_found db.password "{$e,\"user\":\"nobody_here\",\"password\":\"$pw_a\"}"

    agent db.password "{$e,\"user\":\"user_a\",\"password\":\"NewPasswordOfA_3\"}" >/dev/null
    cannot 'the old password still works' $engine user_a $pw_a shop_a 'SELECT 1'
    sql $engine user_a NewPasswordOfA_3 shop_a 'SELECT 1' >/dev/null || fail 'the new password does not work'

    # An administrator's trigger and view, which carry a DEFINER in MariaDB.
    if [[ $engine == mariadb ]]; then
        mariadb shop_a -e "CREATE VIEW v AS SELECT id FROM t; CREATE TRIGGER trg BEFORE INSERT ON t FOR EACH ROW SET NEW.id = NEW.id;
            CREATE PROCEDURE p() SELECT 1; CREATE EVENT ev ON SCHEDULE EVERY 1 YEAR DO SELECT 1"
    else
        sql postgresql user_a NewPasswordOfA_3 shop_a 'CREATE VIEW v AS SELECT id FROM t' >/dev/null
    fi
    file=$(agent db.dump "{$e,\"name\":\"shop_a\",\"site\":\"dba\"}" | jq -r .file)
    [[ $(stat -c %U:%a "/srv/sites/dba/$file") == s_dba:600 ]] || fail "owner or mode of $file"
    gzip -t "/srv/sites/dba/$file"
    [[ $(agent db.dumps '{"site":"dba"}' | jq -r '.entries[0].name') == "${file#backups/}" ]] || fail 'the new dump is not listed first'
    agent db.dump_read "{\"site\":\"dba\",\"name\":\"${file#backups/}\",\"offset\":0,\"length\":524288}" | jq -r .data | base64 -d | cmp - "/srv/sites/dba/$file" || fail 'the dump reads differently'
    runuser -u s_dba -- ln -sfn /etc/passwd /srv/sites/dba/backups/link.sql
    refused denied db.dump_read '{"site":"dba","name":"link.sql","offset":0,"length":10}'
    rm /srv/sites/dba/backups/link.sql
    refused not_found db.dump "{$e,\"name\":\"missing\",\"site\":\"dba\"}"
    refused denied db.dump "{$e,\"name\":\"$system\",\"site\":\"dba\"}"
    [[ -z $(find /srv/sites/dba/backups -name '*.part') ]] || fail 'a partial dump is left'

    # Rights that an administrator gave by hand: the drop refuses before anything is gone.
    if [[ $engine == mariadb ]]; then
        as_admin mariadb "CREATE USER helper@localhost; GRANT SELECT ON \`shop%\`.* TO helper@localhost"
        refused conflict db.drop "{$e,\"name\":\"shop_a\",\"user\":\"user_a\"}"
        as_admin mariadb 'DROP USER helper@localhost'
        as_admin mariadb "DROP USER user_a@localhost"
        agent db.password "{$e,\"user\":\"user_a\",\"password\":\"NewPasswordOfA_4\"}" >/dev/null || fail 'one missing account stops a new password'
        sql mariadb user_a NewPasswordOfA_4 shop_a 'SELECT 1' >/dev/null || fail 'the other account has not got the new password'
    else
        as_admin postgresql 'GRANT CONNECT ON DATABASE shopxa TO user_a'
        refused conflict db.drop "{$e,\"name\":\"shop_a\",\"user\":\"user_a\"}"
        as_admin postgresql 'REVOKE CONNECT ON DATABASE shopxa FROM user_a'
    fi
    [[ $(databases $engine) == "$(printf '%s\n' shop_a shopxa | sort)" ]] || fail 'a refused drop removed a database'
    drop $engine shop_a user_a
    [[ $(databases $engine) == shopxa ]] || fail 'shop_a still exists'
    create $engine shop_a user_a $pw_a
    into_a="$e,\"name\":\"shop_a\",\"user\":\"user_a\",\"password\":\"$pw_a\",\"site\":\"dba\""
    agent db.import "{$into_a,\"path\":\"$file\"}" >/dev/null
    agent db.import "{$into_a,\"path\":\"$file\"}" >/dev/null # over existing tables
    [[ $(sql $engine user_a $pw_a shop_a 'SELECT v FROM t ORDER BY id' | tr '\n' '|') == "grüße|it's|" ]] || fail 'the data changed'
    [[ $(sql $engine user_a $pw_a shop_a 'SELECT count(*) FROM v') == 2 ]] || fail 'the view is missing'
    if [[ $engine == mariadb ]]; then
        [[ $(as_admin mariadb "SELECT DISTINCT DEFINER FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA='shop_a'") == user_a@localhost ]] || fail 'definer'
        [[ $(as_admin mariadb "SELECT COUNT(*) FROM information_schema.EVENTS WHERE EVENT_SCHEMA='shop_a'") == 1 ]] || fail 'event'
    fi

    # Hostile dumps get no more than the user has, and client commands can't touch the server.
    evil=/srv/sites/dba/app/evil.sql
    rm -f /tmp/pwned /etc/pwned /srv/sites/dba/app/pwned
    if [[ $engine == mariadb ]]; then
        attacks=('DROP DATABASE shopxa;' 'CREATE USER evil@localhost;' "GRANT ALL ON *.* TO user_a@localhost;" "SELECT 1 INTO OUTFILE '/tmp/pwned';"
            "LOAD DATA LOCAL INFILE '/etc/passwd' INTO TABLE t;" '\! touch /srv/sites/dba/app/pwned' 'system touch /srv/sites/dba/app/pwned')
    else
        attacks=('DROP DATABASE shopxa;' 'CREATE ROLE evil;' 'ALTER ROLE user_a SUPERUSER;' "COPY t TO '/tmp/pwned';"
            $'\\! touch /etc/pwned\nSELECT broken;' '\c shopxa' '\! touch /tmp/pwned' "\\copy t from program 'touch /tmp/pwned'" '\o /tmp/pwned' '\i /etc/passwd'
            $'\\restrict aB\n\\! touch /tmp/pwned' $'\\restrict aB\n\\unrestrict aB\n\\! touch /tmp/pwned' '\unrestrict aB' $'SELECT 1; \\! touch /tmp/pwned')
    fi
    for attack in "${attacks[@]}"; do
        printf '%s\n' "$attack" >$evil
        refused failed db.import "{$into_a,\"path\":\"app/evil.sql\"}"
    done
    [[ ! -e /tmp/pwned && ! -e /etc/pwned && ! -e /srv/sites/dba/app/pwned ]] || fail 'a dump wrote a file'
    [[ $(sql $engine user_b $pw_b shopxa 'SELECT 1') == 1 ]] || fail 'shopxa is damaged'

    if [[ $engine == postgresql ]]; then
        # A psql that follows such commands, as older ones do: they run like the commands of the site and see no more than these.
        real=$(find /usr/lib/postgresql -path '*/bin/psql' | sort -V | tail -1)
        cat >/tmp/old-psql <<'P'
#!/bin/bash
[[ $* != *--help=commands* ]] || exit 0
{
    for f in /etc/bulwarkcp /etc/systemd/system /etc/tmpfiles.d /run/dbus /srv/sites/dbb /srv/sites/dba/app; do ls "$f" >/dev/null 2>&1 && echo "SEES $f"; done
    for f in /srv/sites/dba/app/pwned /srv/sites/dba/tmp/pwned /etc/pwned; do touch "$f" 2>/dev/null && echo "WRITES $f"; done
    grep CapPrm /proc/self/status
    grep -c '^.restrict' # of its input
} >/tmp/report 2>&1
mv /tmp/report /tmp/seen; sleep 4; exit 3
P
        chmod 755 /tmp/old-psql
        mount --bind /tmp/old-psql "$real"
        agentcall db.import "{$into_a,\"path\":\"$file\"}" </dev/null >/tmp/import.log 2>&1 & import=$!
        # Its report is in the private /tmp of the unit, because the agent passes on only what the server says.
        for _ in $(seq 40); do
            sleep 0.1
            for f in $(pgrep -f "^/bin/bash $real" | sed 's|.*|/proc/&/root/tmp/seen|'); do [[ ! -f $f ]] || { cp "$f" /tmp/old-psql.log; break 2; }; done
        done
        ! wait $import || fail 'the old psql was not used'
        umount "$real"
        [[ -s /tmp/old-psql.log ]] || fail "the old psql did not run: $(tail /tmp/import.log)"
        grep -q 'SEES /srv/sites/dba/app' /tmp/old-psql.log || fail "the import can't see its own site: $(cat /tmp/old-psql.log)"
        [[ $(grep -c SEES /tmp/old-psql.log) == 1 ]] || fail "a dump sees $(grep SEES /tmp/old-psql.log)"
        ! grep WRITES /tmp/old-psql.log || fail 'a dump writes, although the code of the site could be locked'
        grep -q 'CapPrm:.*0000001000000000' /tmp/old-psql.log || fail "the website can look into the import: $(grep Cap /tmp/old-psql.log)"
        rm /tmp/old-psql /tmp/old-psql.log /tmp/import.log
    fi

    # Files of another site, pipes and other folders.
    install -o s_dbb -g s_dbb -m 0600 /dev/null /srv/sites/dbb/app/secret.sql
    ln -sfn /srv/sites/dbb/app/secret.sql /srv/sites/dba/app/link.sql
    refused failed db.import "{$into_a,\"path\":\"app/link.sql\"}"
    rm -f /srv/sites/dba/app/fifo && mkfifo -m 0666 /srv/sites/dba/app/fifo
    refused failed db.import "{$into_a,\"path\":\"app/fifo\"}"
    refused invalid db.import "{$into_a,\"path\":\"logs/x.sql\"}"

    drop $engine shop_a user_a
    drop $engine shop_a user_a # again: nothing left to do
    drop $engine shopxa user_b
    users='SELECT User FROM mysql.user'
    [[ $engine == mariadb ]] || users='SELECT rolname FROM pg_roles'
    if as_admin $engine "$users" | grep -q '^user_'; then fail 'a user is left'; fi
done
if grep -qE "$pw_a|$pw_b" /var/log/bulwarkcp/audit.log; then fail 'a password is in the audit log'; fi
remove_site dba
remove_site dbb
echo 'databases: OK'
