#!/usr/bin/env bash
# A site's nginx snippet can't read files of other sites. Proves the attack on nginx itself first, then that the agent refuses
# it, and that the snippets it accepts lead nowhere. Runs as root inside a disposable VM.
set -euo pipefail
source "$(dirname "$0")/fixture.sh"

command -v jq >/dev/null && command -v curl >/dev/null || apt-get install -y -q jq curl >/dev/null
/usr/lib/bulwarkcp/bulwarkcp-agent setup >/dev/null
site() { # name snippet [kind port]
    jq -nc --arg n "$1" --arg s "$2" --arg k "${3:-static}" --argjson p "${4:-0}" '{site:{name:$n,kind:$k,domains:[$n+".test"],docroot:"public",
        php:{memory_mb:128,upload_mb:16,max_execution_s:30,max_children:4,display_errors:false},front_controller:false,port:$p,
        limits:{memory_mb:512,cpu_percent:100,tasks:100},https_redirect:false,hsts:false,maintenance:false,suspended:false,lock_code:false,
        rate_limit_rps:0,hotlink_protection:false,memcached_mb:0,redis_mb:0,snippet:$s}}'
}
drop() {
    for name in victim evil; do
        agent site.trash "{\"name\":\"$name\",\"trash_id\":\"20260101-aaaaaaaa\"}" >/dev/null || true
        agent site.purge "{\"name\":\"$name\",\"trash_id\":\"20260101-aaaaaaaa\"}" >/dev/null || true
    done
}
trap drop EXIT
agent site.apply "$(site victim '')" >/dev/null
agent site.apply "$(site evil '')" >/dev/null
echo 'other site' | runuser -u s_victim -- tee /srv/sites/victim/app/public/config.txt >/dev/null
echo 'own private' | runuser -u s_evil -- tee /srv/sites/evil/app/private.txt >/dev/null
runuser -u s_evil -- mkdir -p '/srv/sites/evil/app/public/index.php?' /srv/sites/evil/app/public/new
echo page | runuser -u s_evil -- tee /srv/sites/evil/app/public/new/page.txt >/dev/null
get() { curl -s --path-as-is --globoff --max-time 5 --resolve evil.test:80:127.0.0.1 "${@:2}" "http://evil.test$1"; }
up=../../../victim/app/public/config.txt
vhost=/etc/bulwarkcp/nginx/sites/evil.conf
by_hand() { # puts a snippet into the vhost without asking the agent
    agent site.apply "$(site evil 'set $marker 1;')" >/dev/null
    python3 - "$1" "$vhost" <<'P'
import sys
snippet, path = sys.argv[1:]
text = open(path).read()
assert "set $marker 1;" in text
open(path, "w").write(text.replace("set $marker 1;", snippet))
P
    nginx -t -q || fail "nginx refuses: $1"
    systemctl reload nginx; sleep 0.5
}
attack() { # snippet, request, curl options
    by_hand "$1"
    [[ $(get "${@:2}") == 'other site' ]] || fail "the attack does not work, so refusing it proves nothing: $1"
    refused invalid site.apply "$(site evil "$1")"
}

echo '== the name of a group hides a variable in all sites'
guarded() { curl -sI --resolve victim.test:80:127.0.0.1 http://victim.test/config.txt | grep -qi '^x-content-type-options: nosniff'; }
guarded || fail "the header is missing without an attack"
named='location ~ "^/zz(?<bcp_nosniff>q)?$" { return 204; }'
by_hand "$named"
! guarded || fail "the attack does not work, so refusing it proves nothing"
refused invalid site.apply "$(site evil "$named")"
agent site.apply "$(site evil '')" >/dev/null
sleep 0.5
guarded || fail "the header did not come back"

echo '== attacks that work on nginx are refused'
attack 'location /x { try_files /$arg_f =404; }' "/x?f=$up"
attack 'location /x { try_files /$http_x_file =404; }' /x -H "X-File: $up"
attack 'location /x { try_files /$cookie_f =404; }' /x -H "Cookie: f=$up"
attack 'location /x { try_files "/index.php?$args" =404; }' "/x?/../$up"
attack 'set $d ..; location /x { try_files /$d/$d/$d/victim/app/public/config.txt =404; }' /x
attack 'location /x { rewrite ^ /../../../victim/app/public/config.txt break; }' /x
attack 'location ~ ^/x(.*)$ { rewrite ^/x(.*)$ /$1/$1/$1/victim/app/public/config.txt break; }' /x..
attack 'location ~ ^/x(.*)$ { try_files /$1/$1/$1/victim/app/public/config.txt =404; }' /x..
attack 'if ($arg_f ~ (.*)) { set $f $1; } location /x { try_files /$f =404; }' "/x?f=$up"
attack 'location ^~ /. { } rewrite ^/x(.*)$ /$1/$1/$1/victim/app/public/config.txt last;' /x..

echo '== accepted snippets lead nowhere'
agent site.apply "$(site evil 'rewrite ^/x(.*)$ /$1 last; rewrite ^/old/(.*)$ /new/$1 last; location ~ \.txt$ { expires 7d; }')" >/dev/null
[[ $(get /old/page.txt) == page ]] || fail 'a normal rewrite does not work'
for path in /x../private.txt /x..%2fprivate.txt "/x../$up" "/x..%0a/$up"; do
    [[ $(get "$path" -o /dev/null -w '%{http_code}') == 40[04] ]] || fail "$path: $(get "$path")"
done
agent site.apply "$(site evil 'location /front/ { try_files $uri $uri/ /new/page.txt$is_args$args; }')" >/dev/null
[[ $(get '/front/nothing?/../../x') == page ]] || fail 'the front controller pattern does not work'
for path in "/front/$up" "/front/..%2f$up" "/front/%2e%2e/$up"; do [[ $(get "$path") != *'other site'* ]] || fail "$path"; done

echo '== the same for a proxy, whose vhost has no document root'
agent site.apply "$(site evil 'rewrite ^/x(.*)$ /$1/$1/$1/$1/$1/etc/passwd last; location ~ passwd$ { expires 1d; }' proxy 9000)" >/dev/null
[[ $(get /x.. -o /dev/null -w '%{http_code}') == 404 ]] || fail 'proxy'
for port in 8443 844 80; do for kind in proxy app; do refused invalid site.apply "$(site evil '' $kind $port | jq -c '.site.command=["node"]')"; done; done
echo 'snippets: OK'
