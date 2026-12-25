#!/usr/bin/env bash
# An update of PHP reaches the running sites, new errors are noticed, and the way back works and lasts. The newer versions are the
# installed packages under a higher number, from a repository inside the VM. Runs as root inside a disposable VM.
set -euo pipefail
source "$(dirname "$0")/fixture.sh"
php=$(php -r 'echo PHP_MAJOR_VERSION, ".", PHP_MINOR_VERSION;')
command -v jq >/dev/null || apt-get install -y -q jq >/dev/null
command -v dpkg-scanpackages >/dev/null || apt-get install -y -q --no-install-recommends dpkg-dev >/dev/null
work=/var/tmp/php-update; site=up$RANDOM; unit=bulwarkcp-site-$site.service; marker=/usr/share/php/bcp-new-version
rm -rf $work; mkdir -p $work/repo
version() { dpkg-query -W -f '${Version}' "php$php-common"; }
exe() { readlink "/proc/$(systemctl show -P MainPID $unit)/exe"; }
get() { curl -s -o /dev/null -w '%{http_code}' -H "Host: $site.test" "http://127.0.0.1/${1:-}"; }
call() { agent "$@" | tail -n 1; }
is() { [[ $2 == "$3" ]] || fail "$1: got '$2', want '$3'"; echo "ok  $1"; }
old=$(version)
clean_up() {
    [[ $(version) == "$old" ]] || agent php.rollback "{\"php\":\"$php\"}" >/dev/null || echo 'PHP keeps the test version' >&2
    local id="{\"name\":\"$site\",\"trash_id\":\"20260101-phpupdat\"}"
    agent site.trash "$id" >/dev/null && agent site.purge "$id" >/dev/null || echo 'the site was not removed' >&2
    rm -f /etc/apt/sources.list.d/bcp-test.list "/etc/apt/preferences.d/bulwarkcp-php${php/./-}-skip"
    rm -rf $work; apt-get update -q >/dev/null 2>&1 || true
    remove_site $site
}
trap clean_up EXIT

echo '== the packages of the installed version are kept'
agent package.list '{"refresh":true}' >/dev/null
folder=$(find "/var/lib/bulwarkcp-php/$php" -mindepth 1 -maxdepth 1 -type d)
is 'one version is kept' "$(wc -l <<<"$folder")" 1

publish() { # version number that replaces the old one, file to add
    local new=$1 deb dir
    rm -rf $work/repo/* $work/tree
    for deb in "$folder"/*.deb; do
        dir=$work/tree/$(basename "$deb" .deb); mkdir -p "$dir"; dpkg-deb -R "$deb" "$dir"
        grep -q "^Version: $old\$" "$dir/DEBIAN/control" || continue
        sed -i "s/${old//./\\.}/$new/g" "$dir/DEBIAN/control"
        [[ $(basename "$dir") != php$php-common_* || -z ${2:-} ]] || install -D -m 0644 /dev/null "$dir$2"
        [[ $(basename "$dir") != php$php-fpm_* || ${3:-} != broken ]] || printf '#!/bin/sh\nexit 1\n' >"$dir/usr/sbin/php-fpm$php"
        dpkg-deb --root-owner-group -Zgzip -z1 -b "$dir" $work/repo >/dev/null &
    done
    wait
    (cd $work/repo && dpkg-scanpackages -m . >Packages 2>/dev/null)
    echo "deb [trusted=yes] file:$work/repo ./" >/etc/apt/sources.list.d/bcp-test.list
}

make_site $site
install -d -o s_$site -g s_$site /srv/sites/$site/app/public
printf '<?php if (is_file("%s")) { undefined_since_update(); } echo "fine";' $marker >/srv/sites/$site/app/public/index.php
chown s_$site:s_$site /srv/sites/$site/app/public/index.php
agent site.apply '{"site":{"name":"'$site'","kind":"php","domains":["'$site'.test"],"docroot":"public","php_version":"'"$php"'",
    "php":{"memory_mb":128,"upload_mb":16,"max_execution_s":30,"max_children":3,"display_errors":false},"limits":{"memory_mb":512,"cpu_percent":100,"tasks":128}}}' >/dev/null ||
    fail 'the site could not be created'
is 'the site answers' "$(get)" 200

echo '== an update reaches the running site and is noticed when it breaks it'
publish 99.1 $marker
since=$(date +%s)
out=$(call package.upgrade '{"security_only":false}')
is 'the new version' "$(jq -r '.php[0] | "\(.php) \(.to) \(.way_back)"' <<<"$out")" "$php 99.1 true"
is 'no site failed' "$(jq -c .sites_failed <<<"$out")" '[]'
is 'the site runs the new program' "$(exe)" "/usr/sbin/php-fpm$php"
check() { call php.check "{\"php\":\"$php\",\"since\":$since}" | jq -c --arg s $site '[.problems[] | select(.site == $s) | .problem]'; }
is 'no errors yet' "$(check)" '[]'
for _ in 1 2 3; do is 'the page fails' "$(get)" 500; done
sleep 1
is 'the errors are noticed' "$(check)" '["error"]'

echo '== the way back'
out=$(call php.rollback "{\"php\":\"$php\"}")
is 'the old version is back' "$(jq -r .version <<<"$out") $(version)" "$old $old"
is 'the site works again' "$(get)" 200
is 'the site runs the old program' "$(exe)" "/usr/sbin/php-fpm$php"
[[ -z $(dpkg --audit) ]] || fail 'dpkg is not clean'
call package.upgrade '{"security_only":false}' >/dev/null
is 'the bad version is not installed again' "$(version)" "$old"

echo '== a newer one is installed; one that does not start is noticed and undone'
publish 99.2 '' broken
since=$(date +%s)
out=$(call package.upgrade '{"security_only":false}')
is 'the newer version' "$(version)" 99.2
is 'the site is named' "$(jq -r --arg s $site '.sites_failed | index($s) != null' <<<"$out")" true
is 'the check says so' "$(check)" '["start"]'
call php.rollback "{\"php\":\"$php\"}" >/dev/null
is 'the site works again' "$(version) $(get)" "$old 200"
refused not_found php.rollback "{\"php\":\"$php\"}"
echo 'php_update: OK'
