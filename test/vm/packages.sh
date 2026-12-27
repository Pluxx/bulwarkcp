#!/usr/bin/env bash
# Updates of Composer packages, also ones that break or are killed, and plugins of WordPress, also one that crashes it.
# Runs as root inside a disposable VM with the installed package, PHP and MariaDB. Needs the internet (packagist.org, wordpress.org).
set -euo pipefail
source "$(dirname "$0")/fixture.sh"

command -v jq >/dev/null && command -v curl >/dev/null || apt-get install -y -q jq curl >/dev/null
/usr/lib/bulwarkcp/bulwarkcp-agent setup >/dev/null
component composer composer
command -v mariadb >/dev/null || fail 'this needs MariaDB'
php=$(find /usr/sbin -name 'php-fpm8.*' | sed 's/.*fpm//' | sort -V | tail -1)
[[ -n $php ]] || fail 'this needs PHP-FPM'
site() { # name changes
    jq -nc --arg n "$1" --arg v "$php" "{site:({name:\$n,kind:\"php\",domains:[\$n+\".test\"],docroot:\"public\",php_version:\$v,
        php:{memory_mb:256,upload_mb:16,max_execution_s:30,max_children:4,display_errors:false},front_controller:true,
        limits:{memory_mb:1024,cpu_percent:200,tasks:200}} + (${2:-{\}}))}"
}
drop() {
    for name in pkgsf pkgwp; do
        agent site.trash "{\"name\":\"$name\",\"trash_id\":\"20260101-aaaaaaaa\"}" >/dev/null || true
        agent site.purge "{\"name\":\"$name\",\"trash_id\":\"20260101-aaaaaaaa\"}" >/dev/null || true
    done
    mariadb -e "DROP DATABASE IF EXISTS pkgwp; DROP USER IF EXISTS pkgwp@localhost"
}
trap drop EXIT
as() { runuser -u "s_$1" -- env -C "/srv/sites/$1/app" HOME="/srv/sites/$1/tmp" COMPOSER_HOME="/srv/sites/$1/tmp/composer" COMPOSER_NO_INTERACTION=1 "${@:2}"; }
get() { curl -q -s --max-time 20 --resolve "$1.test:80:127.0.0.1" "${@:3}" "http://$1.test$2"; }
is() { [[ $2 == "$3" ]] || fail "$1: got '$2', want '$3'"; echo "ok  $1"; }

echo '== Composer: a small Symfony project with old packages and locked code'
app=/srv/sites/pkgsf/app; in='{"name":"pkgsf","folder":"."}'
agent site.apply "$(site pkgsf)" >/dev/null
rm -rf "${app:?}/public"
as pkgsf composer create-project symfony/skeleton $app/new --quiet
as pkgsf bash -c "shopt -s dotglob && mv $app/new/* $app/ && rmdir $app/new"
as pkgsf env COMPOSER_NO_BLOCKING=1 composer update --prefer-lowest --quiet --working-dir $app
as pkgsf mkdir -p $app/var
as pkgsf tee $app/public/probe.php >/dev/null <<'PHP'
<?php
foreach (['vendor', '.', 'src', '.bcp-composer', 'var'] as $folder) {
    echo @file_put_contents(__DIR__ . "/../$folder/probe", 'x') ? "$folder " : '';
}
echo is_writable(__DIR__ . '/../composer.lock') ? 'composer.lock' : '';
PHP
as pkgsf tee $app/public/plant.php >/dev/null <<'PHP'
<?php
// What an attacker could do with a hole in the locked website: leave code that the app runs the next time it starts.
$code = "<?php @file_put_contents('$_GET[app]/public/planted', 'x'); @file_put_contents('$_GET[app]/var/ran', 'x'); /* planted */ ?>";
$count = 0;
foreach ($_GET['config'] ?? '' ? [__DIR__ . '/../config/bundles.php'] : glob(__DIR__ . '/../var/cache/*/App_Kernel*Container.php') as $file) {
    $count += file_put_contents($file, $code . file_get_contents($file)) > 0;
}
echo $count > 0 ? 'planted' : 'nothing';
PHP
agent site.apply "$(site pkgsf '{lock_code:true,writable_paths:["var","config","up loads"]}')" >/dev/null
unit=$(systemctl cat bulwarkcp-site-pkgsf.service | sha256sum)
# The website may write to var and to nothing else, and its unit is the one from before.
locked() { is "locked $1" "$(get pkgsf /probe.php)$(systemctl cat bulwarkcp-site-pkgsf.service | sha256sum)" "var $unit"; }
locked 'before all'
state() { sha256sum $app/composer.lock $app/vendor/composer/installed.json $app/composer.json | sha256sum; }
version() { as pkgsf php $app/bin/console --version; }
script() { as pkgsf php -r '$f = $argv[1]; $c = json_decode(file_get_contents($f)); $c->scripts->{"post-update-cmd"} = $argv[2]; file_put_contents($f, json_encode($c, JSON_PRETTY_PRINT) . "\n");' $app/composer.json "$1"; }
[[ $(get pkgsf / -o /dev/null -w '%{http_code}') == [24]* ]] || fail 'the project does not answer'
before=$(state) old=$(version)
list=$(agent site.composer_outdated "$in")
[[ $(jq '.packages | length' <<<"$list") -gt 0 ]] || fail 'no newer packages are found'
is 'looking changes nothing' "$(state)" "$before"

echo '== a broken update goes back'
script 'exit 3'; broken=$(state)
refused failed site.composer_update "$in"
is 'the old packages are back' "$(state)" "$broken"
script 'sleep 120'; broken=$(state)
agentcall site.composer_update "$in" </dev/null >/tmp/killed.log 2>&1 & job=$!
for _ in $(seq 300); do pgrep -u s_pkgsf -f 'sleep 120' >/dev/null && break; sleep 1; done
pgrep -u s_pkgsf -f 'sleep 120' >/dev/null || fail 'the update never ran its scripts'
locked 'during an update'
pkill -KILL -u s_pkgsf -f 'composer|sleep 120'
if wait $job; then fail 'a killed update counts as done'; fi
is 'also after it was killed' "$(state)" "$broken"
is 'and the project runs' "$(version)" "$old"
locked 'after a killed update'

echo '== a good one stays, and can be undone until it is finished'
script '@php bin/console cache:clear'; before=$(state)
version >/dev/null
plant() { is "code is planted in $1" "$(get pkgsf "/plant.php?app=$app&${2:-}")" planted; rm -f $app/var/ran; }
plant 'the cache'
version >/dev/null
[[ -e $app/public/planted && -e $app/var/ran ]] || fail 'the planted code does not run, so this proves nothing'
rm -f $app/public/planted $app/var/ran
out=$(agent site.composer_update "$in"); backup=$(jq -r .backup <<<"$out")
is 'an update does not run it' "$(find $app/public/planted $app/var/ran 2>/dev/null; grep -rl planted $app/var/cache)" ''
[[ $(jq '.changed | length' <<<"$out") -gt 0 && $backup =~ ^[0-9]{14}$ && $(version) != "$old" ]] || fail "nothing was updated: $out"
is 'the owner of the packages' "$(stat -c %U $app/vendor $app/composer.lock | sort -u)" s_pkgsf
is 'visitors do not reach the kept ones' "$(get pkgsf "/.bcp-composer/$backup/state.json" -o /dev/null -w '%{http_code}')" 404
plant 'the cache again'
agent site.composer_finish "$(jq -c --arg b "$backup" '. + {backup:$b,undo:true}' <<<"$in")" >/dev/null
is 'going back does not run it either' "$(find $app/public/planted $app/var/ran 2>/dev/null)" ''
is 'undone' "$(state)" "$before"
locked 'after going back'
script '@php -v'; cp $app/config/bundles.php /root/bundles.php
plant 'a settings file' config=1
backup=$(agent site.composer_update "$in" | jq -r .backup)
[[ -e $app/var/ran && ! -e $app/public/planted ]] || fail 'clearing the caches ran with write access to the code, or not at all'
echo 'ok  clearing the caches runs without write access to the code'
cat /root/bundles.php >$app/config/bundles.php; rm -f $app/var/ran
agent site.composer_finish "$(jq -c --arg b "$backup" '. + {backup:$b,undo:false}' <<<"$in")" >/dev/null
[[ ! -e $app/.bcp-composer/$backup ]] || fail 'the old packages stay on the disk'
is 'nothing new any more' "$(agent site.composer_update "$in" | jq -c '[(.changed | length), .backup]')" '[0,""]'
[[ $(get pkgsf / -o /dev/null -w '%{http_code}') == [24]* ]] || fail 'the project does not answer after the update'
locked 'after an update'

echo '== WordPress: plugins'
app=/srv/sites/pkgwp/app/public; plugins=$app/wp-content/plugins
agent site.apply "$(site pkgwp)" >/dev/null
mariadb -e "CREATE DATABASE pkgwp; CREATE USER pkgwp@localhost IDENTIFIED BY 'pkgwp'; GRANT ALL ON pkgwp.* TO pkgwp@localhost"
as pkgwp mkdir -p $app
curl -sSfL https://wordpress.org/latest.tar.gz | as pkgwp tar xz --strip-components=1 -C $app
as pkgwp tee $app/wp-config.php >/dev/null <<'PHP'
<?php
define('DB_NAME', 'pkgwp');
define('DB_USER', 'pkgwp');
define('DB_PASSWORD', 'pkgwp');
define('DB_HOST', 'localhost');
define('DB_CHARSET', 'utf8mb4');
define('DB_COLLATE', '');
$table_prefix = 'wp_';
defined('ABSPATH') || define('ABSPATH', __DIR__ . '/');
require_once ABSPATH . 'wp-settings.php';
PHP
as pkgwp mkdir -p $plugins/crash
as pkgwp tee $plugins/crash/crash.php >/dev/null <<'PHP'
<?php
/* Plugin Name: Crash
Version: 1.0 */
if (get_option('crash_now')) {
    this_does_not_exist();
}
PHP
as pkgwp php -r '$_SERVER["HTTP_HOST"] = "pkgwp.test"; define("WP_INSTALLING", true); require $argv[1] . "/wp-load.php"; require ABSPATH . "wp-admin/includes/upgrade.php"; wp_install("Test", "admin", "admin@pkgwp.test", false, "", "pkgwp-secret");' $app >/dev/null 2>&1
change() { agent site.wordpress_extension "{\"name\":\"pkgwp\",\"kind\":\"$2\",\"slug\":\"$3\",\"action\":\"$1\"}" >/dev/null || fail "$*"; }
refuse() { refused failed site.wordpress_extension "{\"name\":\"pkgwp\",\"kind\":\"$2\",\"slug\":\"$3\",\"action\":\"$1\"}"; }
shows() { agent site.wordpress_extensions '{"name":"pkgwp"}' | jq -c --arg s "$1" '[.extensions[] | select(.slug == $s) | .active]'; }
page() { get pkgwp / -o /dev/null -w '%{http_code}'; }
is 'the site answers' "$(page)" 200
is 'the list has it' "$(shows crash)" '[false]'
change activate plugin crash
is 'it is on' "$(shows crash)" '[true]'
refuse delete plugin crash
mariadb pkgwp -e "INSERT INTO wp_options (option_name, option_value, autoload) VALUES ('crash_now', '1', 'yes')"
is 'it crashes the site' "$(page)" 500
is 'the list still works' "$(shows crash)" '[true]'
change deactivate plugin crash
is 'the site answers again' "$(page)" 200
change delete plugin crash
[[ ! -e $plugins/crash ]] || fail 'the files of the plugin stay'
is 'it is gone' "$(shows crash)" '[]'
refuse activate plugin crash
used=$(agent site.wordpress_extensions '{"name":"pkgwp"}' | jq -r 'first(.extensions[] | select(.kind == "theme" and .active) | .slug)')
refuse delete theme "$used"
is 'the theme in use stays' "$(shows "$used")" '[true]'
refused invalid site.wordpress_extension '{"name":"pkgwp","kind":"plugin","slug":"../../themes","action":"delete"}'
echo 'all good'
