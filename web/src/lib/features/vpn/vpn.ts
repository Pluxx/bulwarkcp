import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { jobOver, startJob } from '#lib/jobs.svelte.ts';
import { keys } from '#lib/keys.ts';
import { queryClient } from '#lib/query.ts';
import { ensureIdentity } from '#lib/session.svelte.ts';

export type Vpn = Schemas['Vpn'];
export type VpnDevice = Schemas['VpnDevice'];
export type VpnInput = Schemas['VpnInput'];
export type VpnWarning = Vpn['warnings'][number];

export const MOST_DEVICES = 50;
/** WireGuard shakes hands every two minutes while something is sent. */
const CONNECTED_S = 180;

/** Asked anew whenever the page opens: only the kernel knows who is connected. */
export const vpnOptions = () => ({ queryKey: keys.vpn, queryFn: () => ok(api.GET('/vpn')), staleTime: 0 });

/** `now` in Unix seconds is when the server answered. */
export const isConnected = ({ handshake_at }: Pick<VpnDevice, 'handshake_at'>, now: number): boolean => handshake_at > 0 && now - handshake_at < CONNECTED_S;

export const inputOf = ({ port, internet, panel, dns, endpoint }: Vpn): VpnInput => ({ port, internet, panel, dns, endpoint });

/** Runs a job of the VPN until it is over and the page shows its result. */
export async function vpnJob(call: Promise<Schemas['JobRef']>, onaccepted?: () => void): Promise<void> {
  const id = await startJob(call);
  onaccepted?.();
  await jobOver(id);
  await queryClient.invalidateQueries({ queryKey: keys.vpn });
}

/** The API takes all settings at once, so the others are sent as they are now. */
export async function changeVpn(change: Partial<VpnInput>, onaccepted?: () => void): Promise<void> {
  await ensureIdentity(); // the question can take minutes, so it comes before reading
  const current = await queryClient.fetchQuery(vpnOptions());
  await vpnJob(ok(api.PUT('/vpn', { body: { ...inputOf(current), ...change } })), onaccepted);
}

/** The server is the first in its network, such as 10.77.0.0/24. */
export const serverIn = (network: string): string => network.replace(/\.0\/24$/, '.1');

const isIpv4 = (text: string): boolean => /^\d{1,3}(\.\d{1,3}){3}$/.test(text) && text.split('.').every((part) => Number(part) < 256);

/** One or two IPv4 addresses as the server wants them; undefined when they are something else. */
export function parseDns(text: string): string | undefined {
  const list = text.split(/[\s,;]+/).filter(Boolean);
  return list.length > 0 && list.length < 3 && list.every(isIpv4) ? list.join(', ') : undefined;
}

export const isPort = (port: number | null): port is number => port !== null && Number.isInteger(port) && port >= 1024 && port <= 65535;

/** A name or an address, without "https://", a port or a path. */
export const isEndpoint = (text: string): boolean => isIpv4(text) || /^[\da-f:]*:[\da-f:]*:[\da-f:.]*$/i.test(text) || (/^([a-z\d]([a-z\d-]*[a-z\d])?\.)+[a-z][a-z\d-]*[a-z\d]$/i.test(text) && text.length <= 253);

/** The apps name the tunnel after the file, and some take only 15 plain characters. */
export function fileName(host: string): string {
  const name = (/^[\d.]+$|:/.test(host) ? host : host.split('.')[0]!).toLowerCase().replace(/[^a-z\d]+/g, '-');
  return `${`vpn-${name}`.slice(0, 15).replace(/-+$/, '')}.conf`;
}

/** What to run on the server when another firewall is in the way. */
export const commandsFor = (port: number) => ({
  port: `sudo ufw allow ${port}/udp`,
  ufw: 'sudo ufw route allow in on bcp-vpn',
  docker: 'sudo iptables -I DOCKER-USER -i bcp-vpn -j ACCEPT && sudo iptables -I DOCKER-USER -o bcp-vpn -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT',
});
