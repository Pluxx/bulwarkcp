import type { Schemas } from '#lib/api/types.ts';
import { byRank, type Hole } from '#lib/features/security/holes.ts';

export type PackageRow = { name: string; current: string; /** Within what composer.json allows; empty when there is nothing to install. */ update: string; latest: string; holes: Hole[] };

/** Packages with a newer version or a known hole, those with holes first. */
export function packageRows(packages: readonly Schemas['ComposerPackage'][], holes: readonly Hole[]): PackageRow[] {
  const rows = new Map(packages.map(({ name, current, newest, latest }): [string, PackageRow] => [name, { name, current, update: newest === current ? '' : newest, latest, holes: [] }]));
  for (const hole of byRank(holes)) {
    const row = rows.get(hole.package) ?? { name: hole.package, current: hole.version, update: '', latest: '', holes: [] };
    // The two looks may be hours apart: a hole of a version that is gone no longer counts.
    if (row.current.replace(/^v/, '') === hole.version.replace(/^v/, '')) rows.set(row.name, { ...row, holes: [...row.holes, hole] });
  }
  return [...rows.values()].sort((a, b) => Number(b.holes.length > 0) - Number(a.holes.length > 0) || a.name.localeCompare(b.name));
}

type Extension = Schemas['WordPressExtension'];
/** Known holes first, then what waits for an update. */
export const sortExtensions = (extensions: readonly Extension[]): Extension[] =>
  extensions.toSorted((a, b) => b.holes - a.holes || Number(b.update !== '') - Number(a.update !== '') || a.name.localeCompare(b.name));
