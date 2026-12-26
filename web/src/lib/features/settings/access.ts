import type { Settings } from './queries.ts';

/** One address or network per line; commas and spaces are fine too. */
export const splitNetworks = (text: string) => [...new Set(text.split(/[\s,;]+/).filter(Boolean))];

/** The groups of an address as one number, and its length in bits. */
function numberOf(address: string): { value: bigint; bits: number } | undefined {
  const v4 = address.split('.').map(Number);
  if (/^\d+(\.\d+){3}$/.test(address) && v4.every((part) => part < 256)) return { value: v4.reduce((sum, part) => (sum << 8n) | BigInt(part), 0n), bits: 32 };
  if (!/^[\da-f:]+$/i.test(address) || !address.includes(':')) return undefined;
  const [head, tail, more] = address.split('::').map((half) => half.split(':').filter(Boolean));
  const groups = tail ? [...head!, ...Array<string>(Math.max(0, 8 - head!.length - tail.length)).fill('0'), ...tail] : head!;
  if (more || groups.length !== 8 || groups.some((group) => group.length > 4)) return undefined;
  return { value: groups.reduce((sum, group) => (sum << 16n) | BigInt(`0x${group}`), 0n), bits: 128 };
}

/** Whether an entry of the list, an address or a network, includes the address. */
export function covers(entry: string, address: string): boolean {
  const [base = '', size] = entry.split('/');
  const network = numberOf(base);
  const wanted = numberOf(address);
  if (!network || !wanted || network.bits !== wanted.bits || (size !== undefined && !/^\d{1,3}$/.test(size))) return false;
  const rest = BigInt(Math.max(0, network.bits - Number(size ?? network.bits)));
  return network.value >> rest === wanted.value >> rest;
}

/** The panel can also have the public address of the server instead of a name. */
export const isAddress = (host: string): boolean => numberOf(host) !== undefined;
export const panelUrl = (host: string): string => `https://${host.includes(':') ? `[${host}]` : host}`;

export type Warning = 'tunnelOnly' | 'everyone' | 'newName' | 'address' | 'removed';
/** What a change of the access settings can cost the person who makes it. */
export function warningsFor(before: Pick<Settings, 'hostname' | 'panel_ips'>, after: Pick<Settings, 'hostname' | 'panel_ips'>): Warning[] {
  if (!after.hostname) return before.hostname ? ['tunnelOnly'] : [];
  return [
    ...(before.hostname && before.hostname !== after.hostname ? [isAddress(after.hostname) ? ('address' as const) : ('newName' as const)] : []),
    ...(after.panel_ips.some((network) => network.endsWith('/0')) ? ['everyone' as const] : []),
    ...(before.panel_ips.some((network) => !after.panel_ips.includes(network)) ? ['removed' as const] : []),
  ];
}
