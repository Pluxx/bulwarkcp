#!/usr/bin/env bash
# Blocked countries and networks: the real list, exceptions, scope, lock-out, boot. Runs as root inside a disposable VM.
set -euo pipefail
source "$(dirname "$0")/fixture.sh"
command -v jq >/dev/null || apt-get install -y -q jq >/dev/null
file=/etc/bulwarkcp/firewall/blocks.nft
block() { agent firewall.block "$1" | tail -n 1; }
reach() { ip netns exec blk timeout 2 bash -c "exec 3<>/dev/tcp/$1/$2" 2>/dev/null; }
shut() { if reach "$1" "$2"; then return 1; fi; }
clean_up() {
    ip netns del blk 2>/dev/null || true
    ip link del bk0 2>/dev/null || true
    block '{}' >/dev/null || true
    [[ -z ${web:-} ]] || kill "$web" 2>/dev/null || true
}
trap clean_up EXIT
clean_up
ip netns add blk
ip link add bk0 type veth peer name bk1 netns blk
ip addr add 198.18.8.1/24 dev bk0
ip addr add 2001:db8:8::1/64 dev bk0 nodad
ip link set bk0 up
ip netns exec blk bash -c 'ip addr add 198.18.8.2/24 dev bk1; ip addr add 2001:db8:8::2/64 dev bk1 nodad; ip link set bk1 up'
if ! ss -Hltn 'sport = :80' | grep -q .; then python3 -m http.server 80 --bind :: --directory /var/empty >/dev/null 2>&1 & web=$!; sleep 1; fi
port=80
reach 198.18.8.1 22 || fail 'SSH is not reachable'
reach 2001:db8:8::1 22 || fail 'SSH is not reachable over IPv6'
reach 198.18.8.1 $port || fail 'the web port is not reachable'

echo '== networks'
[[ $(block '{"networks":["198.18.8.0/25","198.18.8.0/24","2001:db8:8::/48"]}' | jq .ranges) == 2 ]] || fail 'number of ranges'
shut 198.18.8.1 22 || fail 'IPv4 gets through'
shut 2001:db8:8::1 22 || fail 'IPv6 gets through'
reach 198.18.8.1 $port || fail 'the web port has to stay open'
block '{"networks":["198.18.8.0/24"],"web":true}' >/dev/null
shut 198.18.8.1 $port || fail 'the web port is open'
block '{"networks":["198.18.8.0/24"],"allow":["198.18.8.2"],"web":true}' >/dev/null
reach 198.18.8.1 22 || fail 'the exception has no effect'

echo '== nobody blocks themselves'
sum=$(sha256sum "$file")
refused locks_out firewall.block '{"networks":["198.18.8.0/24"],"caller":"198.18.8.2"}'
refused invalid firewall.block '{"countries":["RU } accept"]}'
[[ $(sha256sum "$file") == "$sum" ]] || fail 'a refused change left something behind'
reach 198.18.8.1 22 || fail 'a refused change has an effect'

echo '== the way back works without the file'
rm "$file"
block '{}' >/dev/null
if nft list table inet bulwarkcp_blocks >/dev/null 2>&1; then fail 'the table stays without its file'; fi

echo '== countries'
start=$SECONDS
ranges=$(block '{"countries":["CN","RU"]}' | jq .ranges)
echo "$ranges ranges in $((SECONDS - start)) s"
((ranges > 5000)) || fail 'too few'
nft get element inet bulwarkcp_blocks blocked_4 '{ 77.88.8.8 }' >/dev/null || fail 'an address in Russia is missing'
if nft get element inet bulwarkcp_blocks blocked_4 '{ 193.0.6.139 }' >/dev/null 2>&1; then fail 'an address in the Netherlands is blocked'; fi
refused locks_out firewall.block '{"countries":["RU"],"caller":"77.88.8.8"}'
refused invalid firewall.block '{"countries":["XX"]}'

echo '== boot, other rules, off'
nft delete table inet bulwarkcp_blocks
systemctl restart bulwarkcp-blocks
systemctl is-enabled -q bulwarkcp-blocks || fail 'not loaded at boot'
nft get element inet bulwarkcp_blocks blocked_4 '{ 77.88.8.8 }' >/dev/null || fail 'missing after a boot'
agent firewall.apply '{"rules":[],"confirm_token":"blocks-token-0000001"}' >/dev/null
nft get element inet bulwarkcp_blocks blocked_4 '{ 77.88.8.8 }' >/dev/null || fail 'the firewall rules replace the blocks'
block '{}' >/dev/null
[[ ! -e $file ]] || fail 'the file stays'
if nft list table inet bulwarkcp_blocks >/dev/null 2>&1; then fail 'the table stays'; fi
echo 'blocks: OK'
