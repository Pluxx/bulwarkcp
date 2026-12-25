import type { Schemas } from '#lib/api/types.ts';

/** Why a change to many sites left some out: one line per site, "shop.example.com: This site doesn't run PHP." */
export const skippedText = (skipped: readonly Schemas['SkippedSite'][], sites: readonly Pick<Schemas['SiteSummary'], 'id' | 'domain'>[] = []): string =>
  skipped.map(({ site_id, reason }) => `${sites.find(({ id }) => id === site_id)?.domain ?? `#${site_id}`}: ${reason}`).join('\n');
