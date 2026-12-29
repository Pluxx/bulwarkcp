#!/usr/bin/env bash
# Installs the packages that "bulwarkcp setup" would download, for the "ready" snapshot. Runs inside a VM, called by: bin/vm prepare
# Only packages: no panel, no repository and no setting may stay, so setup still has to do all of its own work.
set -euo pipefail
[[ $(hostname) == bcp-* ]] || exit 1
export DEBIAN_FRONTEND=noninteractive
# shellcheck disable=SC1091
. /etc/os-release
apt() { apt-get -o DPkg::Lock::Timeout=600 -q "$@"; }

systemctl stop unattended-upgrades.service apt-daily.timer apt-daily-upgrade.timer 2>/dev/null || true
if [[ $ID == ubuntu ]]; then # Debian 13 has PHP 8.4 itself. Same rules as suryPreferences in internal/agent/server/components.go
    printf 'Types: deb\nURIs: https://packages.sury.org/php\nSuites: %s\nComponents: main\nSigned-By: /root/sury-php.gpg\n' "$VERSION_CODENAME" >/etc/apt/sources.list.d/prepare.sources
    printf 'Package: %s\nPin: origin packages.sury.org\nPin-Priority: %s\n\n' 'php-common libpcre2-8-0' 600 'php7.* php8.*' 100 '*' -1 >/etc/apt/preferences.d/prepare
    install -m 0644 /root/sury-php.gpg /etc/apt/keyrings/prepare.gpg
    sed -i 's#/root/sury-php.gpg#/etc/apt/keyrings/prepare.gpg#' /etc/apt/sources.list.d/prepare.sources
fi
apt -o APT::Update::Error-Mode=any update
apt --with-new-pkgs upgrade -y

# Nothing starts while it is installed: setup refuses a PHP service that somebody else runs.
printf '#!/bin/sh\nexit 101\n' >/usr/sbin/policy-rc.d
chmod 0755 /usr/sbin/policy-rc.d
php=()
for extension in cli fpm mysql pgsql sqlite3 mbstring xml curl zip gd intl bcmath apcu redis imagick soap opcache; do php+=("php8.4-$extension"); done
apt install -y nginx nftables openssh-server acl ca-certificates git logrotate curl gpgv \
    mariadb-server mariadb-client fail2ban python3-systemd "${php[@]}"
systemctl disable --quiet php8.4-fpm.service

rm -f /usr/sbin/policy-rc.d /etc/apt/sources.list.d/prepare.sources /etc/apt/preferences.d/prepare /etc/apt/keyrings/prepare.gpg /root/sury-php.gpg
apt clean
