import type { FeatureName, Schemas } from '#lib/api/types.ts';

export type Component = Schemas['ComponentInfo'];
export type Group = 'php' | 'node' | 'databases' | 'caches' | 'tools' | 'other';

const KNOWN: Record<string, { group: Group; needs?: FeatureName }> = {
  mariadb: { group: 'databases', needs: 'databases' }, postgresql: { group: 'databases', needs: 'databases' }, ldb: { group: 'databases', needs: 'databases' },
  docker: { group: 'tools', needs: 'docker' }, crowdsec: { group: 'tools' }, fail2ban: { group: 'tools' },
  memcached: { group: 'caches' }, redis: { group: 'caches' },
  nginx: { group: 'tools' }, ssh: { group: 'tools' }, git: { group: 'tools' }, restic: { group: 'tools' }, composer: { group: 'tools' }, 'wp-cli': { group: 'tools' },
};
const GROUPS: Group[] = ['php', 'node', 'databases', 'caches', 'tools', 'other'];

export function describe(id: string): { group: Group; needs?: FeatureName } {
  if (/^(?:franken)?php\d/.test(id)) return { group: 'php' };
  if (/^node\d/.test(id)) return { group: 'node' };
  return KNOWN[id] ?? { group: 'other' };
}

/** Updated by installing it again, because it comes from no package of the system. */
export const updatesAlone = (id: string) => /^node\d/.test(id) || id === 'composer' || id === 'wp-cli';

/** By group. What belongs to a feature that is off is left out, unless it is installed. */
export function componentGroups(all: Component[], on: (name: FeatureName) => boolean): { group: Group; items: Component[] }[] {
  const shown = all.filter(({ id, installed }) => {
    const { needs } = describe(id);
    return installed || !needs || on(needs);
  });
  return GROUPS.map((group) => ({ group, items: shown.filter(({ id }) => describe(id).group === group) })).filter(({ items }) => items.length);
}
