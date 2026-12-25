#!/usr/bin/env bash
# Installs every component of the agent. Runs as root inside a disposable VM: test/vm/components.sh [component...]
set -euo pipefail

fail() { echo "FAIL: $*" >&2; exit 1; }
install() {
    echo "== $1"
    agentcall component.install "{\"component\":\"$1\"}" </dev/null >/tmp/component.log 2>&1 || { tail -n 15 /tmp/component.log >&2; fail "$1"; }
}
masked() {
    for unit in "$@"; do
        [[ $(systemctl show -p LoadState --value "$unit") == masked ]] || fail "$unit is not masked"
        [[ $(systemctl show -p ActiveState --value "$unit") == inactive ]] || fail "$unit runs"
    done
}
node_is() { "/opt/bulwarkcp/runtimes/node/$1/bin/node" --version | grep -q "^v$1\." || fail "node $1"; }

# Signs in with a token, as the panel does.
check_ldb() {
    local dir=/etc/bulwarkcp/ldb token answer engine
    [[ $(stat -c %U:%G:%a $dir/config.php) == root:bulwarkcp-ldb:640 && $(stat -c %U:%G:%a $dir/sso_secret) == root:bulwarkcp:640 ]] || fail 'LDB: owner or mode'
    local before
    before=$(cat $dir/sso_secret)
    install ldb
    [[ $(cat $dir/sso_secret) == "$before" ]] || fail 'LDB: the secret changed'
    agentcall system.info '{}' </dev/null | grep -q '"ldb"' || fail 'system.info does not list LDB'
    for engine in mariadb postgresql; do
        agentcall db.drop "{\"engine\":\"$engine\",\"name\":\"ldbtest\",\"user\":\"ldbtest\"}" </dev/null >/dev/null
        agentcall db.create "{\"engine\":\"$engine\",\"name\":\"ldbtest\",\"user\":\"ldbtest\",\"password\":\"PasswordForLDB_1\"}" </dev/null >/dev/null
        # shellcheck disable=SC2016
        token=$(php -r '$b = fn($s) => rtrim(strtr(base64_encode($s), "+/", "-_"), "="); $t = "";
            $c = ["preset" => $argv[1], "user" => "ldbtest", "password" => "PasswordForLDB_1", "database" => "ldbtest", "iat" => time(), "exp" => time() + 60, "nonce" => $b(random_bytes(16))];
            $k = hash_hkdf("sha256", trim(file_get_contents("/etc/bulwarkcp/ldb/sso_secret")), 32, "ldb-sso v1 aes-256-gcm", ""); $iv = random_bytes(12);
            $x = openssl_encrypt(json_encode($c), "aes-256-gcm", $k, OPENSSL_RAW_DATA, $iv, $t, "\x01", 16); echo $b("\x01$iv$x$t");' "$engine")
        answer=$(curl -s -o /dev/null -w '%{http_code}' --data-urlencode "token=$token" http://127.0.0.1:844/sso.php)
        [[ $answer == 303 ]] || fail "LDB: signing in to $engine gave $answer"
        answer=$(curl -s -o /dev/null -w '%{http_code}' --data-urlencode "token=$token" http://127.0.0.1:844/sso.php)
        [[ $answer != 303 ]] || fail 'LDB: a token worked twice'
        agentcall db.drop "{\"engine\":\"$engine\",\"name\":\"ldbtest\",\"user\":\"ldbtest\"}" </dev/null >/dev/null
    done
}

components=("$@")
[[ $# -gt 0 ]] || components=(restic mariadb postgresql memcached redis php8.3 php7.4 php8.5 php8.6 frankenphp8.5 composer wp-cli ldb docker crowdsec node20 node22 node24 node26)

for c in "${components[@]}"; do
    install "$c"
    case $c in
        restic) restic version ;;
        mariadb) mariadb -N -e 'SELECT VERSION()' ;;
        postgresql) runuser -u postgres -- psql -Atc 'SHOW server_version' ;;
        memcached) masked memcached.service ;;
        redis) masked redis-server.service ;;
        php*)
            masked "$c-fpm.service"
            modules=$("$c" -m)
            for m in mysqli pgsql sqlite3 mbstring xml curl zip gd intl bcmath apcu redis imagick soap 'Zend OPcache'; do
                grep -qix "$m" <<<"$modules" || fail "$c has no $m"
            done
            "$c" -v | head -n 1
            ;;
        frankenphp*)
            masked frankenphp.service
            modules=$(php-zts -m)
            for m in mysqli pgsql sqlite3 pdo_mysql pdo_pgsql mbstring xml curl zip gd intl bcmath apcu redis imagick soap fileinfo 'Zend OPcache'; do
                grep -qix "$m" <<<"$modules" || fail "$c has no $m"
            done
            compgen -G '/usr/local/share/ca-certificates/Caddy*' >/dev/null && fail 'the package added a certificate authority'
            ! ss -Hltnp | grep frankenphp || fail 'FrankenPHP listens on a port'
            frankenphp version
            ;;
        composer) COMPOSER_ALLOW_SUPERUSER=1 composer --version ;;
        wp-cli) wp --allow-root --version ;;
        docker)
            masked docker.socket docker.service containerd.service
            docker --version
            for file in dockerd-rootless-setuptool.sh newuidmap slirp4netns pasta; do command -v "$file" >/dev/null || fail "$file"; done
            ;;
        crowdsec)
            systemctl is-active crowdsec
            apt-cache policy crowdsec | grep -q '\*\*\*.*' && cscli version 2>&1 | head -n 1
            systemctl is-active crowdsec-firewall-bouncer
            nft list table ip crowdsec >/dev/null && nft list table ip6 crowdsec6 >/dev/null || fail 'the bouncer has no tables'
            ;;
        ldb) check_ldb ;;
        node*) node_is "${c#node}" ;;
    esac
done

if [[ $# -eq 0 ]]; then
    install node22 # again: nothing to do
    [[ $(dpkg-query -W -f '${Version}' php8.3-cli) != *sury* ]] || fail 'PHP 8.3 is not the one from Ubuntu'
    php8.3 -m | grep -x redis >/dev/null || fail 'PHP 8.3 lost its extensions'
    [[ -z $(apt-get -s upgrade | grep -E '^Inst php8.3') ]] || fail 'the PHP repository replaces packages from Ubuntu'
    policy() { apt-cache policy "$1" | awk '/Candidate/ {print $2}'; }
    [[ $(policy php8.4-cli) == *debsuryorg* && $(policy php-common) == *debsuryorg* ]] || fail 'PHP does not come from the PHP repository'
    # shellcheck disable=SC2046
    foreign=$(apt-cache policy $(grep -h ^Package: /var/lib/apt/lists/packages.sury.org_*_Packages | awk '{print $2}' | grep -vE '^php([78]\.|-common$)|^libpcre2-8-0$' | sort -u) |
        awk '/Candidate/ && /sury/')
    [[ -z $foreign ]] || fail "the PHP repository may supply other packages: $foreign"
    # shellcheck disable=SC2046
    foreign=$(apt-cache policy $(grep -h ^Package: /var/lib/apt/lists/pkg.henderkes.com_*_Packages | awk '{print $2}' | grep -vE '^(frankenphp$|php-zts)' | sort -u) |
        awk '/Candidate/ && /henderkes/')
    [[ -z $foreign ]] || fail "the FrankenPHP repository may supply other packages: $foreign"
    while read -r name; do
        if apt-get -qq --print-uris download "$name" 2>/dev/null | grep -qE 'docker\.com|packagecloud'; then fail "a repository may supply $name"; fi
    done < <(grep -h ^Package: /var/lib/apt/lists/{download.docker.com,packagecloud.io}_*_Packages | awk '{print $2}' |
        grep -vxE 'docker-ce(-cli|-rootless-extras)?|containerd\.io|docker-(buildx|compose)-plugin|crowdsec(-firewall-bouncer-nftables)?' | sort -u)
    [[ $(policy docker-ce) != '(none)' && $(policy crowdsec) != '(none)' ]] || fail 'no updates for Docker or CrowdSec'
    if agentcall component.install '{"component":"php8.9"}' </dev/null 2>/dev/null; then fail 'PHP 8.9 does not exist'; fi
    apt-get check -q
fi
echo 'components: OK'
