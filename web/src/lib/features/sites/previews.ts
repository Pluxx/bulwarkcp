import type { Schemas } from '#lib/api/types.ts';
import { messages } from '#lib/i18n/index.ts';
import { cleanDomain, isDomain } from './draft.ts';

const t = messages('sites.previewCheck', { domain: 'Enter a domain such as preview.example.com.', range: 'Enter a whole number from {min} to {max}.' });

export type PreviewSettings = Schemas['PreviewSettings'];
export const RANGES = { keep_days: [1, 90], max: [1, 20] } as const;
/** `domain`: main domain of the site. */
export const newPreviews = (domain: string): PreviewSettings => ({ enabled: true, domain: `preview.${domain.replace(/^(\*\.|www\.)/, '')}`, keep_days: 14, databases: true, max: 5 });

const isWithin = (value: unknown, [min, max]: readonly [number, number]) => Number.isInteger(value) && (value as number) >= min && (value as number) <= max;
/** What the server would refuse, by field. */
export function previewProblems({ domain, keep_days, max }: PreviewSettings): Record<string, string | false> {
  const name = cleanDomain(domain);
  const range = (field: keyof typeof RANGES) => t('range', { min: RANGES[field][0], max: RANGES[field][1] });
  return {
    'previews.domain': (!isDomain(name) || name.startsWith('*.')) && t('domain'),
    'previews.keep_days': !isWithin(keep_days, RANGES.keep_days) && range('keep_days'), 'previews.max': !isWithin(max, RANGES.max) && range('max'),
  };
}

/** All that is stored: a change of the previews must not lose the rest. */
export const withPreviews = ({ repository, ref, build, shared, keep, check_path }: Schemas['GitDeploy'], previews: PreviewSettings): Schemas['GitDeployInput'] => ({
  repository, ref, build, shared, keep, ...(check_path !== undefined && { check_path }), previews: { ...previews, domain: cleanDomain(previews.domain) },
});
