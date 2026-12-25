import { createContext } from 'svelte';
import type { Schemas } from '#lib/api/types.ts';

export type Site = Schemas['Site'];
export type SiteConfig = Schemas['SiteConfig'];

/** The open site, set by the layout: `const site = $derived(openSite()())`. */
export const [openSite, setOpenSite] = createContext<() => Site>();

export const mainDomain = ({ config, name }: Site) => config.domains[0] ?? name;
/** Address in the browser; a wildcard cannot be opened. */
export function siteUrl(site: Site): string | undefined {
  const domain = site.config.domains.find((name) => !name.startsWith('*.'));
  const secure = (site.certificate?.not_after ?? 0) * 1000 > Date.now();
  return domain && `${secure ? 'https' : 'http'}://${domain}/`;
}

/** PHP and apps have processes; static files and proxies are served by nginx alone. */
export const hasProcess = (kind: SiteConfig['kind']) => kind === 'php' || kind === 'app';

/** Same words as the site list. */
export function tlsState({ certificate }: Site, now = Date.now() / 1000): Schemas['SiteSummary']['tls'] {
  if (!certificate) return 'none';
  const { not_after: end, renew_at: renew, state } = certificate;
  if (!end) return state === 'failed' ? 'failed' : 'pending';
  if (end < now) return 'expired';
  return end < now + 14 * 86_400 && renew < now ? 'expiring' : 'valid';
}

/** Names the certificate does not contain. "*.example.com" covers one level only. */
export function uncovered(domains: readonly string[], certificate: readonly string[]): string[] {
  return domains.filter((domain) => !certificate.includes(domain) && !certificate.includes(domain.replace(/^[^.]+/, '*')));
}
