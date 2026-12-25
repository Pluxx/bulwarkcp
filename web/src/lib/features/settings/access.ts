import type { Settings } from './queries.ts';

/** One address or network per line; commas and spaces are fine too. */
export const splitNetworks = (text: string) => [...new Set(text.split(/[\s,;]+/).filter(Boolean))];

export type Warning = 'tunnelOnly' | 'everyone' | 'newName' | 'removed';
/** What a change of the access settings can cost the person who makes it. */
export function warningsFor(before: Pick<Settings, 'hostname' | 'panel_ips'>, after: Pick<Settings, 'hostname' | 'panel_ips'>): Warning[] {
  if (!after.hostname) return before.hostname ? ['tunnelOnly'] : [];
  return [
    ...(before.hostname && before.hostname !== after.hostname ? ['newName' as const] : []),
    ...(after.panel_ips.some((network) => network.endsWith('/0')) ? ['everyone' as const] : []),
    ...(before.panel_ips.some((network) => !after.panel_ips.includes(network)) ? ['removed' as const] : []),
  ];
}
