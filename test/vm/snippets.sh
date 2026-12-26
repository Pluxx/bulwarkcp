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
by_hand() { # guards, snippet: puts it into the vhost without asking the agent. Guards: "all", "map" (only the one of the root) or "none"
    agent site.apply "$(site evil "set \$marker 1; ${size:-}" "${kind:-static}" "${port:-0}")" >/dev/null
    python3 - "$1" "$2" "$vhost" <<'P'
import re, sys
guards, snippet, path = sys.argv[1:]
text = open(path).read()
def swap(old, new):
    global text
    text, n = re.subn(old, lambda _: new, text, flags=re.S)
    assert n, old
swap(r"set \$marker 1;", snippet)
if guards != "all":
    swap(r'    if \(\$uri ~ "\[\\x00-.*?\n    }\n', "")
    swap(r'    location ~ "\(\?:\^\|/\).*?\n    }\n', "")
if guards == "none":
    if "root /dev/null;" in text:
        swap(r"    root /dev/null;\n", "")
    else:
        swap(r"        error_page 444 /;\n", "")
        swap(r"\$bcp_outside", "")
    swap("include /etc/bulwarkcp/nginx/acme.conf;", "location ^~ /.well-known/acme-challenge/ { alias /var/lib/bulwarkcp/acme-challenge/; }")
open(path, "w").write(text)
P
    nginx -t -q || fail "nginx refuses: $2"
    systemctl reload nginx; sleep 0.5
}
attack() { # snippet, request, curl options
    by_hand none "$1"
    [[ $(get "${@:2}") == 'other site' ]] || fail "the attack does not work, so refusing it proves nothing: $1"
    refused invalid site.apply "$(site evil "$1" "${kind:-static}" "${port:-0}")"
}
# The vhost has to hold as well, because an older version of the panel may have accepted the snippet.
rewrite_attack() {
    attack "$@"
    for guards in map all; do
        by_hand $guards "$1"
        [[ $(get "${@:2}") != *'other site'* ]] || fail "guards of the vhost ($guards): $1"
    done
}

echo '== the name of a group hides a variable in all sites'
guarded() { curl -sI --resolve victim.test:80:127.0.0.1 http://victim.test/config.txt | grep -qi '^x-content-type-options: nosniff'; }
guarded || fail "the header is missing without an attack"
named='location ~ "^/zz(?<bcp_nosniff>q)?$" { return 204; }'
by_hand all "$named"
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

echo '== rewrites past the guards of the vhost'
file=victim/app/public/config.txt
three='rewrite "^/t/a(\.\.)/a(\.\.)/a(\.\.)/(.*)$" /$1/$2/$3/$4 last;'
four='rewrite "^/t/a(\.\.)/a(\.\.)/a(\.\.)/a(\.\.)/(.*)$" /$1/$2/$3/$4/$5 last;'
rewrite_attack 'location ^~ /. { } rewrite ^/x(.*)$ /$1/$1/$1/victim/app/public/config.txt last;' /x..
rewrite_attack "error_page 404 = @fb; location @fb { } $three" "/t/a../a../a../$file"
size='client_max_body_size 1;' rewrite_attack "error_page 413 = @fb; location @fb { } $three" "/t/a../a../a../$file" -X GET -d xxxx
rewrite_attack "${four/\/\$1/\/.well-known\/acme-challenge\/\$1}" "/t/a../a../a../a../srv/sites/$file"
rewrite_attack "rewrite ^/x(\\.)/\$ \$1/ last; location ~ ^\\./\$ { try_files /.\$uri/.\$uri/.\$uri/$file =404; }" /x./
kind=proxy port=9000 rewrite_attack "location ^~ /. { } $four" "/t/a../a../a../a../srv/sites/$file"
# The check accepts these, because the vhost refuses the line break before the snippet sees it.
for snippet in "rewrite ^/old/(.*)\$ /\$1/\$1/\$1/$file last; error_page 404 = @fb; location @fb { }" \
    "rewrite '^/qx([^/]*[^./])\$' /old/\$1; rewrite ^/old/(.*) /\$1/\$1/\$1/$file last; error_page 404 = @fb; location @fb { }" \
    "location ^~ /. { } error_page 404 = @fb; location @fb { rewrite ^/old/(.*)\$ /\$1/\$1/\$1/$file last; }"; do
    by_hand none "$snippet"
    request=/old/..%0a
    [[ $snippet != *qx* ]] || request=/qx..%0ay # the first rewrite moves the line break to where the second one stops at it
    [[ $(get $request) == 'other site' ]] || fail "the line break does not work, so refusing it proves nothing"
    agent site.apply "$(site evil "$snippet")" >/dev/null
    sleep 0.5
    [[ $(get $request -o /dev/null -w '%{http_code}' || true) == 000 ]] || fail "line break: $snippet"
done

refused invalid site.apply "$(site evil 'set $BCP_outside "";')"

echo '== accepted snippets lead nowhere'
agent site.apply "$(site evil 'rewrite ^/old/(.*)$ /new/$1 last; rewrite ^/new(.*)\.v[0-9]+\.txt$ /new$1.txt last; error_page 404 = @lost; location @lost { return 404 lost; }
    location = /single { try_files /new/$uri @page; } location @page { rewrite ^ /new/page.txt last; } location ~ \.txt$ { expires 7d; }')" >/dev/null
sleep 0.5
for path in /old/page.txt /new/page.v12.txt /single; do [[ $(get $path) == page ]] || fail "a normal rewrite does not work: $path"; done
[[ $(get /nothing) == lost ]] || fail 'a normal error_page does not work'
[[ $(get /.env -o /dev/null -w '%{http_code}') == 404 ]] || fail 'hidden files'
for path in /old../private.txt /old/..%2f..%2fprivate.txt "/old/../$up" "/old/..%0a/$up"; do
    [[ $(get "$path" -o /dev/null -w '%{http_code}' || true) =~ ^(40[04]|000)$ ]] || fail "$path: $(get "$path")"
done
mkdir -p /var/lib/bulwarkcp/acme-challenge; echo proof >/var/lib/bulwarkcp/acme-challenge/token; chmod 0644 /var/lib/bulwarkcp/acme-challenge/token
[[ $(get /.well-known/acme-challenge/token) == proof ]] || fail 'the challenge of Let'"'"'s Encrypt'
rm /var/lib/bulwarkcp/acme-challenge/token
agent site.apply "$(site evil 'location /front/ { try_files $uri $uri/ /new/page.txt$is_args$args; }')" >/dev/null
[[ $(get '/front/nothing?/../../x') == page ]] || fail 'the front controller pattern does not work'
for path in "/front/$up" "/front/..%2f$up" "/front/%2e%2e/$up"; do [[ $(get "$path") != *'other site'* ]] || fail "$path"; done

echo '== a proxy never points to the panel'
for port in 8443 844 80; do for kind in proxy app; do refused invalid site.apply "$(site evil '' $kind $port | jq -c '.site.command=["node"]')"; done; done
echo 'snippets: OK'
