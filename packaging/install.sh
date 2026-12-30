#!/bin/sh
# Installs BulwarkCP on a fresh Ubuntu 24.04, Ubuntu 26.04 or Debian 13 server.
#   curl -fsSL https://raw.githubusercontent.com/Pluxx/bulwarkcp/main/packaging/install.sh | sudo sh
#   ... | sudo sh -s -- --yes --php=8.4       with options of "bulwarkcp setup"
#   sudo sh install.sh [package.deb] [options of "bulwarkcp setup"]
# Without a package it takes the one of the newest release on GitHub, or of the release in BULWARKCP_VERSION. If there is a signed apt
# repository (BULWARKCP_REPO), it adds that instead.
set -eu

# "task release" fills these in. The variables of the environment replace them only for tests with another repository.
release_repo=''
release_fingerprint=''
releases=https://github.com/Pluxx/bulwarkcp/releases

fail() { echo "install: $*" >&2; exit 1; }

# Which source may supply the panel; the first entry that fits a version counts. The version that is installed outranks a newer
# one, so "apt upgrade" leaves it alone: only "bulwarkcp update" replaces it, because that can go back.
allow_sources() { # host of the repository, or nothing
    printf 'Package: bulwarkcp\nPin: release a=now\nPin-Priority: 100\n\n'
    # The repository may supply nothing but the panel.
    [ -z "$1" ] || printf 'Package: bulwarkcp\nPin: origin "%s"\nPin-Priority: 50\n\nPackage: *\nPin: origin "%s"\nPin-Priority: -1\n\n' "$1" "$1"
    printf 'Package: bulwarkcp\nPin: release *\nPin-Priority: -1\n'
}

# A server that has just started updates itself, and apt doesn't wait for the lock of the package lists.
refresh_packages() {
    tries=1
    until apt-get update -q; do
        [ $tries -lt 6 ] || return 1
        tries=$((tries + 1))
        echo "Trying again in 10 seconds, in case the system is updating itself."
        sleep 10
    done
}

runs() { systemctl is-active --quiet "$1" 2>/dev/null; }

# Services that a hosting server rarely needs and that are not in use here. Switched off, not removed, so one command brings them back.
unused_services() {
    # Only the bases and snapd itself: nothing was installed as a snap.
    if runs snapd.service || runs snapd.socket; then
        [ -n "$(snap list 2>/dev/null | awk 'NR > 1 && $1 !~ /^(core[0-9]*|snapd|bare)$/')" ] || echo snapd.socket snapd.service
    fi
    if runs multipathd.service && ! lsblk -nro TYPE | grep -q mpath; then echo multipathd.socket multipathd.service; fi
    if runs ModemManager.service; then echo ModemManager.service; fi
}

offer_less_services() {
    unused=$(unused_services | tr '\n' ' ')
    [ -n "$unused" ] || return 0
    printf '\nThese services run here, but nothing uses them:\n'
    bytes=0
    for unit in $unused; do
        used=$(systemctl show -P MemoryCurrent "$unit")
        case $used in *[!0-9]* | '') continue ;; esac
        printf '  %s, %s MB of memory\n' "$unit" "$((used / 1048576))"
        bytes=$((bytes + used))
    done
    printf 'Switch them off and save about %s MB? [y/N] ' "$((bytes / 1048576))"
    read -r answer || answer=
    case $answer in
    [yY]*)
        # shellcheck disable=SC2086 # several units
        systemctl disable --now $unused && echo "Off. To undo: sudo systemctl enable --now $unused"
        ;;
    esac
}

install_file() {
    [ -e /etc/apt/preferences.d/bulwarkcp ] || allow_sources '' >/etc/apt/preferences.d/bulwarkcp
    apt-get -o DPkg::Lock::Timeout=600 install -y -q --reinstall "$1" # also a new build of the same version
}

# The checksum finds a damaged download. It comes from the same place, so it doesn't help against somebody who can change the release.
install_from_github() { # version, or nothing for the newest
    [ "$(dpkg --print-architecture)" = amd64 ] || fail "there is a package for Intel and AMD (64-bit) only"
    case $1 in
    '') from=$releases/latest/download ;;
    *[!0-9A-Za-z.]*) fail "BULWARKCP_VERSION must look like 1.2.3" ;;
    *) from=$releases/download/v$1 ;;
    esac
    apt-get -o DPkg::Lock::Timeout=600 install -y -q curl ca-certificates
    folder=$(mktemp -d)
    trap 'rm -rf "$folder"' EXIT
    chmod 0755 "$folder" # apt reads the package without root's rights
    fetch() { curl -fsSL --proto '=https' --retry 3 --max-time 900 --max-filesize "$2" "$from/$1" -o "$folder/$1"; }
    fetch SHA256SUMS 100000 || fail "there is no release at $releases; download a package yourself and pass its path"
    line=$(grep -E '^[0-9a-f]{64}  bulwarkcp_[0-9][0-9A-Za-z.+]*_amd64\.deb$' "$folder/SHA256SUMS") || fail "the release names no package"
    [ "$(printf '%s\n' "$line" | wc -l)" = 1 ] || fail "the release names more than one package"
    name=${line#*  }
    echo "Downloading $name"
    fetch "$name" 500000000 || fail "$name could not be downloaded; try again"
    (cd "$folder" && printf '%s\n' "$line" | sha256sum -c --quiet -) || fail "$name is damaged; try again"
    install_file "$folder/$name"
    rm -rf "$folder" # the script ends with exec, which skips the trap
}

# The signed repository, from which the panel can also update itself. The key belongs to this script's release: its fingerprint is
# compared, never just trusted.
install_from_repository() { # address, fingerprint of its key
    repo=$1 fingerprint=$2
    # The host name also goes into apt's configuration.
    [ "$(printf '%s\n' "$repo" | wc -l)" = 1 ] || fail "BULWARKCP_REPO must be a plain https address"
    host=$(printf '%s\n' "$repo" | sed -nE 's#^https://([a-z0-9.-]+)(:[0-9]+)?(/[A-Za-z0-9._~/-]*)?$#\1#p')
    [ -n "$host" ] || fail "BULWARKCP_REPO must be a plain https address"
    apt-get -o DPkg::Lock::Timeout=600 install -y -q curl gpg
    keys=$(mktemp -d)
    trap 'rm -rf "$keys"' EXIT
    curl -fsS --proto '=https' --max-time 60 --max-filesize 1000000 "$repo/key.gpg" -o "$keys/download"
    keyring() { gpg --homedir "$keys" --batch --quiet --no-autostart "$@"; }
    keyring --import "$keys/download" || fail "the repository key can't be read"
    # Exactly one key: a second one in the file would be trusted by apt as well.
    [ "$(keyring --list-keys --with-colons | grep -c '^pub:')" = 1 ] || fail "the repository key file must hold exactly one key"
    found=$(keyring --list-keys --with-colons | awk -F: '$1 == "fpr" { print $10; exit }')
    [ "$found" = "$fingerprint" ] || fail "the repository key has the fingerprint $found instead of $fingerprint"
    # apt reads keys with another program, which could find more in the downloaded file than gpg did. So it gets what gpg writes.
    keyring --export "$fingerprint" >"$keys/checked"
    [ -s "$keys/checked" ] || fail "the repository key can't be exported"
    install -m 0644 "$keys/checked" /usr/share/keyrings/bulwarkcp.gpg
    rm -rf "$keys" # the script ends with exec, which skips the trap
    allow_sources "$host" >/etc/apt/preferences.d/bulwarkcp
    printf 'Types: deb\nURIs: %s\nSuites: stable\nComponents: main\nSigned-By: /usr/share/keyrings/bulwarkcp.gpg\n' "$repo" >/etc/apt/sources.list.d/bulwarkcp.sources
    refresh_packages
    apt-get -o DPkg::Lock::Timeout=600 install -y -q bulwarkcp
}

# A function, so that nothing runs before the whole script has arrived through a pipe.
main() {
    [ "$(id -u)" -eq 0 ] || fail "run this with sudo"
    [ -d /run/systemd/system ] || fail "this server doesn't run systemd"
    # shellcheck disable=SC1091
    . /etc/os-release
    case $ID:${VERSION_ID:-} in
    ubuntu:24.04 | ubuntu:26.04 | debian:13) ;;
    *) fail "BulwarkCP supports Ubuntu 24.04 LTS, Ubuntu 26.04 LTS and Debian 13; this is $PRETTY_NAME" ;;
    esac
    for other in /usr/local/cpanel /usr/local/psa /www/server/panel /usr/local/hestia; do
        [ ! -e "$other" ] || fail "another hosting panel is installed in $other; use a fresh server"
    done

    export DEBIAN_FRONTEND=noninteractive
    refresh_packages
    repo=${BULWARKCP_REPO:-$release_repo}
    fingerprint=${BULWARKCP_KEY_FINGERPRINT:-$release_fingerprint}
    case ${1:-} in
    *.deb)
        install_file "$(readlink -f "$1")"
        shift
        ;;
    *)
        if [ -n "$repo$fingerprint" ]; then # one without the other is refused
            install_from_repository "$repo" "$fingerprint"
        else
            install_from_github "${BULWARKCP_VERSION:-}"
        fi
        ;;
    esac

    if [ $# -gt 0 ]; then
        exec bulwarkcp setup "$@"
    elif (: </dev/tty) 2>/dev/null; then # it exists without a terminal, too, but does not open
        offer_less_services </dev/tty || echo "The services stay as they are."
        exec bulwarkcp setup </dev/tty
    fi
    echo "Next: sudo bulwarkcp setup"
}

main "$@"
