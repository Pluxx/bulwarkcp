#!/usr/bin/env bash
# Passwords for single folders, error pages and workers of a site. Runs as root inside a disposable VM with the installed package.
set -euo pipefail
source "$(dirname "$0")/fixture.sh"

command -v jq >/dev/null && command -v curl >/dev/null || apt-get install -y -q jq curl >/dev/null
/usr/lib/bulwarkcp/bulwarkcp-agent setup >/dev/null
php=$(find /usr/sbin -name 'php-fpm8.*' | sed 's/.*fpm//' | sort -V | tail -1)
[[ -n $php ]] || fail 'this needs PHP-FPM'
command -v htpasswd >/dev/null || apt-get install -y -q apache2-utils >/dev/null
hash=$(htpasswd -nbBC 5 me pw | cut -d: -f2 | tr -d '\n')
site() { # name kind changes
    jq -nc --arg n "$1" --arg k "$2" --arg v "$php" --arg h "$hash" "{site:({name:\$n,kind:\$k,domains:[\$n+\".test\"],docroot:\"public\",php_version:\$v,
        php:{memory_mb:64,upload_mb:16,max_execution_s:30,max_children:4,display_errors:false},front_controller:false,port:0,
        limits:{memory_mb:512,cpu_percent:100,tasks:100},https_redirect:false,hsts:false,maintenance:false,suspended:false,lock_code:false,
        rate_limit_rps:0,hotlink_protection:false,memcached_mb:0,redis_mb:0,snippet:\"\",basic_auth:[{user:\"me\",hash:\$h}]} + ($3))}"
}
apply() { agent site.apply "$(site "$@")" >/dev/null || fail "site.apply $*"; sleep 0.5; }
drop() {
    for name in daily dailyapp; do
        agent site.trash "{\"name\":\"$name\",\"trash_id\":\"20260101-aaaaaaaa\"}" >/dev/null || true
        agent site.purge "{\"name\":\"$name\",\"trash_id\":\"20260101-aaaaaaaa\"}" >/dev/null || true
    done
}
trap drop EXIT
put() { runuser -u "s_$1" -- sh -c 'mkdir -p "$(dirname "$1")" && cat >"$1"' _ "/srv/sites/$1/app/$2"; }
get() { curl -q -s --path-as-is --globoff --max-time 10 --resolve "$1.test:80:127.0.0.1" "${@:3}" "http://$1.test$2"; }
code() { get "$1" "$2" -o /dev/null -w '%{http_code}' "${@:3}"; }
expect() { local got; got=$(code "${@:2}"); [[ $got == "$1" ]] || fail "$2 $3: $got, not $1"; }
until_() { local i; for ((i = 0; i < ${LIMIT:-50}; i++)); do if "$@"; then return 0; fi; sleep 0.2; done; return 1; }

folders='front_controller:true,protected_paths:["/admin/","/shop/intern"]'
asks() { # name: every way to the folder asks for the password
    local path
    for path in /admin /admin/ /admin/s.txt /admin/x.php /ADMIN/s.txt //admin///s.txt /%61dmin /open/..%2fadmin/s.txt /index.php/admin /index.php//admin/a \
        /INDEX.PHP/admin /shop/intern/a /shop/index.php/intern '/admin;x/s.txt' '/admin?x=1' //x/admin /%2fx/admin /admin/../open/a.txt \
        '/admin/s/%2e%2e/%2E./open/a.txt' '/open\..\admin' /x%5cadmin /admin.json /admin%20 /admin%c2%a0/x /%2561dmin /a%252fadmin; do
        expect 401 "$1" "$path"
        expect 401 "$1" "$path" -X POST -d a=1
    done
    expect 401 "$1" /x -H 'X-Original-URL: /admin'
    expect 401 "$1" /admin/s.txt -u me:wrong
    for path in / /adminer/a.txt /open/a.txt /admin-x '/x?a=/admin' /a/admin; do [[ $(code "$1" "$path") =~ ^(200|404)$ ]] || fail "$1 $path asks for a password"; done
}

echo '== passwords for folders'
refused invalid site.apply "$(site daily php '{protected_paths:["/admin"],basic_auth:[]}')"
refused invalid site.apply "$(site daily php '{protected_paths:["/a/../admin"]}')"
refused invalid site.apply "$(site daily php "{protected_paths:[\"$(printf '/a%.0s' {1..21})\"]}")"
apply daily php "{protected_paths:[\"$(printf '/%%24%%24%%24%%24%%24%.0s' {1..15})\",\"$(printf '/%%C3%%BC%%C3%%BCa%.0s' {1..15})\"]}" # nginx takes the longest ones
apply daily php "{$folders}"
echo '<?php echo "FRONT ", $_SERVER["REQUEST_URI"];' | put daily public/index.php
echo '<?php echo "ADMINPHP";' | put daily public/admin/x.php
echo secret | put daily public/admin/s.txt
echo open | put daily public/open/a.txt
echo adminer | put daily public/adminer/a.txt
asks daily
[[ $(get daily /admin/s.txt -u me:pw) == secret && $(get daily /admin/x.php -u me:pw) == ADMINPHP && $(get daily /adminer/a.txt) == adminer ]] || fail 'the right password'

raw() { # site address header: the status and body of a request that curl would not send
    local answer=''
    for _ in {1..20}; do # nginx hangs up on a long header, sometimes before its answer is read
        answer=$(
            trap '' PIPE
            exec 3<>/dev/tcp/127.0.0.1/80
            printf 'GET %s HTTP/1.1\r\nHost: %s.test\r\n%s\r\nConnection: close\r\n\r\n' "$2" "$1" "$3" >&3 2>/dev/null || true
            timeout 10 cat <&3 2>/dev/null | tr -d '\r\0' || true
        )
        [[ -z $answer ]] || break
    done
    echo "$answer"
}
# nginx finds these errors before it looks at the path, and goes on with the page of the snippet as if somebody had asked for that.
broken() { # site kind settings page
    local way header path answer
    for way in '' '= ' '=200 '; do
        apply "$1" "$2" "{$3,snippet:\"error_page 400 494 501 505 $way$4;\"}"
        for header in "Host: other.test" 'Content-Length: x' 'Transfer-Encoding: x' "X-Long: $(printf 'a%.0s' {1..40000})"; do
            for path in /admin/s.txt /%61dmin/s.txt //x/../admin/s.txt /ADMIN%2fs.txt /index.php/admin/s.txt /shop//intern; do
                answer=$(raw "$1" "$path" "$header")
                [[ $answer == 'HTTP/1.1 401 '* ]] || fail "$1, error_page 400 $way$4, $path with ${header::30}: ${answer::300}"
            done
        done
        expect 200 "$1" /open/a.txt
        expect 401 "$1" /admin/s.txt
    done
    answer=$(raw "$1" /open/a.txt 'Content-Length: x')
    [[ $answer == 'HTTP/1.1 200 '* ]] || fail "$1: a public page lost the error page of the snippet: ${answer::300}"
}
led_on() { # settings: a snippet that leads to the folder behind the script, which FrankenPHP does not get to see
    apply daily php "{$folders,snippet:\"location /go/ { rewrite ^/go/(.*)\$ /index.php/admin/\$1 last; } location /to/ { rewrite ^/to/(.*)\$ /index.php/open/\$1 last; }\"$1}"
    expect 401 daily /go/x
    [[ $(get daily /go/x -u me:pw) == 'FRONT /go/x' && $(get daily /to/x) == 'FRONT /to/x' ]] || fail 'the way through a snippet'
}

rewrites() { # more settings: the password holds after a rewrite and an error page of the snippet, and the cache keeps nothing from there
    apply daily php "{$folders,snippet:\"rewrite ^/secret\$ /admin/x.php last; rewrite ^/admin/moved/(.*)\$ /open/\$1 last; error_page 401 = /index.php;\",page_cache_seconds:60,page_cache_mb:20$1}"
    local path
    for _ in 1 2; do
        for path in /secret /admin/moved/a.txt /admin/nothing /admin/page; do
            expect 401 daily "$path"
            [[ $(get daily "$path") == *'401 Authorization Required'* ]] || fail "$path runs PHP without a password"
        done
        [[ $(get daily /admin/page -u me:pw) == 'FRONT /admin/page' && $(get daily /secret -u me:pw) == ADMINPHP ]] || fail 'the pages with a password'
    done
    if grep -rqaE '^KEY.*/(admin|secret)' /var/cache/bulwarkcp-page-daily; then fail 'a protected page is in the cache'; fi
    get daily /public-page >/dev/null
    get daily /public-page -o /dev/null -D - | grep -qi '^x-cache: hit' || fail 'the other pages are not cached'
}
echo '== a rewrite, an error page of the snippet, the page cache'
rewrites ''
led_on ''

echo '== broken requests'
broken daily php "$folders" /index.php
broken daily php "$folders,page_cache_seconds:60,page_cache_mb:20" /index.php
if grep -rqaiE '^KEY.*(dmin|intern)' /var/cache/bulwarkcp-page-daily; then fail 'a broken request filled the cache with a protected page'; fi

echo '== the same with an app, which gets the address as it was sent'
if command -v python3 >/dev/null; then
    app='{docroot:".",port:3177,command:["python3","-m","http.server","3177","--bind","127.0.0.1"],protected_paths:["/admin","/shop/intern"]}'
    apply dailyapp app "$app"
    echo app | put dailyapp index.txt # an app without files does not start
    apply dailyapp app "$app"
    asks dailyapp
    echo open | put dailyapp open/a.txt
    broken dailyapp app "${app:1:-1}" /index.txt
fi
echo '== the same with FrankenPHP'
component frankenphp8.5 frankenphp
franken='php_version:"8.5",php:{memory_mb:64,upload_mb:16,max_execution_s:30,max_children:4,display_errors:false,runtime:"frankenphp"}'
apply daily php "{$folders,$franken}"
asks daily
[[ $(get daily /admin/s.txt -u me:pw) == secret && $(get daily /admin/x.php -u me:pw) == ADMINPHP && $(get daily /adminer/a.txt) == adminer ]] || fail 'the right password with FrankenPHP'
rewrites ",$franken"
led_on ",$franken"
broken daily php "$folders,$franken" /index.php

echo '== error pages'
for path in /404.php /.env /../x.html; do refused invalid site.apply "$(site daily php "{error_pages:[{code:404,path:\"$path\"}]}")"; done
apply daily php '{basic_auth:[],deny_ips:["127.0.0.2"],error_pages:[{code:403,path:"/403.html"},{code:404,path:"/404.html"},{code:500,path:"/500.html"},{code:503,path:"/none.html"}]}'
for page in 403 404 500; do echo "PAGE$page" | put daily "public/$page.html"; done
echo '<?php http_response_code((int) $_GET["c"]); if ($_GET["c"] != 500) echo "OWN";' | put daily public/code.php
page() { [[ $(get daily "$2" -w ' %{http_code}' "${@:3}" | tr '\n' ' ') == *"$1"* ]] || fail "$2: $(get daily "$2" -w ' %{http_code}' "${@:3}"), not $1"; }
page 'PAGE404  404' /nothing
page 'PAGE404  404' /nothing.php
page 'PAGE404  404' /nothing -X POST -d a=1
page 'PAGE404  404' /.bulwarkcp-error-500
page 'PAGE500  500' '/code.php?c=500'
page 'OWN 404' '/code.php?c=404'
page 'PAGE403  403' /open/a.txt --interface 127.0.0.2
page '503 Service' '/code.php?c=503'
apply daily php '{protected_paths:["/admin"],error_pages:[{code:404,path:"/404.html"}]}' # both at once
page 'PAGE404  404' /nothing
expect 401 daily /admin/nothing
page 'PAGE404  404' /admin/nothing -u me:pw
rm /srv/sites/daily/app/public/404.html
page '404 Not Found' /nothing

echo '== workers'
unit=bulwarkcp-site-daily-worker
show() { systemctl show -P "$2" "$unit-$1.service"; }
running() { [[ $(show "$1" ActiveState) == active ]]; }
restarted() { [[ $(show "$1" MainPID) != "$2" ]] && running "$1"; }
gone() { [[ $(show "$1" ActiveState) =~ ^(inactive|failed)$ ]]; }
queue='{name:"queue",command:["php","queue.php"],count:2,memory_mb:64,max_hours:1}'
refused invalid site.apply "$(site daily php "{workers:[$queue,$queue]}")"
refused invalid site.apply "$(site daily php "{workers:[$queue + {count:9}]}")"
refused invalid site.apply "$(site daily php "{workers:[$queue + {command:[\"no-such-program\"]}]}")"
refused invalid site.apply "$(site daily proxy "{port:3999,workers:[$queue]}")"
[[ -z $(ls /etc/systemd/system/$unit-* 2>/dev/null) ]] || fail 'a refused change left a unit'
echo '<?php while (true) { echo "tick ", getenv("MARK"), "\n"; sleep(1); }' | put daily queue.php
echo '<?php exit(1);' | put daily crash.php
echo '<?php sleep(2);' | put daily short.php
workers="workers:[$queue,{name:\"crash\",command:[\"php\",\"crash.php\"],count:1,memory_mb:64},{name:\"short\",command:[\"php\",\"short.php\"],count:1,memory_mb:64}]"
apply daily php "{$workers}"
until_ running queue@1 && until_ running queue@2 || fail 'the workers do not run'
[[ $(ps -o user= -p "$(show queue@1 MainPID)") == s_daily* ]] || fail 'the user of the worker'
[[ $(readlink "/proc/$(show queue@1 MainPID)/exe") == "/usr/bin/php$php" ]] || fail 'the PHP of the worker'
[[ $(show queue@1 ControlGroup) == */bulwarkcpsite-daily.slice/* && $(show queue@1 MemoryMax) == $((64 << 20)) && $(show queue@1 RuntimeMaxUSec) == 1h ]] || fail 'the limits of the worker'
[[ $(stat -c %a /etc/systemd/system/$unit-queue@.service) == 600 ]] || fail 'others can read the command'
ls /etc/systemd/system/multi-user.target.wants/$unit-queue@2.service >/dev/null || fail 'the workers do not start with the server'
agent site.logs '{"name":"daily","log":"app","lines":50,"since":0}' | grep -q 'worker-queue.*tick' || fail 'the log of the app lacks the worker'

echo '== the website cannot reach into a worker'
# The website has the same user and no capability.
if runuser -u s_daily -- cat "/proc/$(show queue@1 MainPID)/root/etc/hostname" >/dev/null 2>&1; then fail 'the website reads files through a worker'; fi

echo '== pauses after a crash, and none to speak of after a normal end'
sleep 25
crashes=$(show crash@1 NRestarts)
((crashes >= 2 && crashes <= 6)) || fail "$crashes starts of a crashing worker in 25 seconds"
[[ $(show short@1 NRestarts) -ge 2 ]] || fail 'a worker that ends normally does not start again'
echo '<?php sleep(600);' | put daily short.php
short_runs() { running short@1 && [[ $(($(date +%s) - $(date -d "$(show short@1 ActiveEnterTimestamp)" +%s))) -ge 31 ]]; }
LIMIT=800 until_ short_runs || fail 'the worker did not get going'
/usr/lib/bulwarkcp/bulwarkcp-agent idle >/dev/null
[[ $(show short@1 NRestarts) == 0 && $(show crash@1 NRestarts) -gt 0 ]] || fail 'the count of the pauses'

echo '== a restart after changes only'
first=$(show queue@1 MainPID)
apply daily php "{$workers}"
[[ $(show queue@1 MainPID) == "$first" ]] || fail 'applying the same settings restarted a worker'
apply daily php "{$workers,env:[{name:\"MARK\",value:\"new\"}]}"
until_ restarted queue@1 "$first" || fail 'a new variable did not reach the worker'
first=$(show queue@1 MainPID)
agent site.restart '{"name":"daily"}' >/dev/null
until_ restarted queue@1 "$first" || fail 'a restart of the site leaves the worker as it was'

echo '== off while the site is offline'
for state in maintenance suspended; do
    apply daily php "{$workers,$state:true}"
    until_ gone queue@1 && until_ gone crash@1 || fail "workers run although the site is $state"
    [[ -z $(ls /etc/systemd/system/multi-user.target.wants/$unit-* 2>/dev/null) ]] || fail "$state: they would start with the server"
    apply daily php "{$workers}"
    until_ running queue@2 || fail "the workers are not back after $state"
done

echo '== a failed change brings back the workers of before'
refused '.*' site.apply "$(site daily php "{workers:[$queue + {count:1}],snippet:\"location = /x { } location = /x { }\"}")"
until_ running queue@2 || fail 'a worker is missing after going back'

echo '== gone with the setting and with the site'
apply daily php "{workers:[$queue + {count:1}]}"
until_ gone queue@2 && until_ gone crash@1 || fail 'removed workers still run'
until_ running queue@1 || fail 'the kept worker'
[[ $(ls /etc/systemd/system/$unit-*) == "/etc/systemd/system/$unit-queue@.service" ]] || fail 'units of removed workers stay'
agent site.trash '{"name":"daily","trash_id":"20260101-aaaaaaaa"}' >/dev/null
[[ -z $(find /etc/systemd/system -name "$unit-*") ]] || fail 'units stay after the site went to the trash'
if pgrep -u s_daily >/dev/null; then fail 'processes stay after the site went to the trash'; fi
echo 'daily sites: OK'
