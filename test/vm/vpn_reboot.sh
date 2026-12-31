#!/usr/bin/env bash
# The VPN comes back by itself after a restart. Runs as root inside a disposable VM: once before the reboot and once after it.
[[ $(hostname) == bcp-* ]] || exit 1
set -euo pipefail
source "$(dirname "$0")/fixture.sh"
marker=/root/vpn_reboot.boot
boot=$(cat /proc/sys/kernel/random/boot_id)
uplink=$(ip -json route show default | jq -r 'sort_by(.metric // 0)[0].dev')
forwarding() { cat "/proc/sys/net/ipv4/conf/$1/forwarding"; }

if [[ ! -e $marker || $(<$marker) == "$boot" ]]; then
    [[ -x /usr/bin/wg ]] || agent component.install '{"component":"wireguard"}' >/dev/null
    key=$(wg genkey)
    agent vpn.apply "{\"port\":51820,\"internet\":true,\"devices\":[{\"public_key\":\"$(wg pubkey <<<"$key")\",\"preshared_key\":\"$(wg genpsk)\",\"host\":2,\"everything\":true}]}" >/dev/null
    echo "$boot" >$marker
    echo 'vpn_reboot: now reboot and run it again'
    exit 0
fi
rm $marker
mono() { systemctl show -P "$1" "$2"; }
for _ in $(seq 60); do [[ $(mono ExecMainExitTimestampMonotonic bulwarkcp-vpn.service) != 0 && $(systemctl show -P Result bulwarkcp-vpn.service) == success ]] && break; sleep 1; done
[[ $(systemctl show -P Result bulwarkcp-vpn.service) == success ]] || fail "$(systemctl status --no-pager bulwarkcp-vpn.service)"
# The port was taken before anything of a site could run.
journalctl -b --no-pager -u bulwarkcp-vpn-rules.service -o cat | grep -i 'bulwarkcp-agent:' && fail 'the interface did not come up early'
early=$(mono ActiveEnterTimestampMonotonic bulwarkcp-vpn-rules.service)
((early > 0 && early < $(mono ActiveEnterTimestampMonotonic basic.target))) || fail 'the port was free while sites started'
systemctl is-active --quiet bulwarkcp-vpn.path || fail 'nobody watches forwarding'
[[ $(wg show bcp-vpn listen-port) == 51820 && $(wg show bcp-vpn peers | wc -l) == 1 ]] || fail 'the interface has other settings'
nft list table inet bulwarkcp_vpn | grep masquerade >/dev/null || fail 'the rules are missing'
[[ $(forwarding "$uplink") == 1 && $(forwarding bcp-vpn) == 1 ]] || fail 'devices are cut off from the internet'
[[ $(agent vpn.status '{}' | jq .up) == true ]] || fail 'the agent sees no VPN'
agent vpn.apply '{"port":51820,"internet":false,"devices":[]}' >/dev/null
agent vpn.remove '{}' >/dev/null
[[ ! -e /sys/class/net/bcp-vpn && ! -e /etc/bulwarkcp/vpn && ! -e /etc/systemd/system/bulwarkcp-vpn.service ]] || fail 'something stays behind'
[[ $(forwarding "$uplink") == "$(cat /proc/sys/net/ipv4/ip_forward)" ]] || fail 'forwarding stays on'
echo 'vpn_reboot: OK'
