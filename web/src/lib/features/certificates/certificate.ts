import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { cleanDomain } from '#lib/features/sites/draft.ts';
import { keys } from '#lib/keys.ts';

export type Certificate = Schemas['Certificate'];
export type Provider = Schemas['DnsAccountInput']['provider'];

export const certificatesOptions = () => ({ queryKey: keys.certificates, queryFn: () => ok(api.GET('/certificates')) });
export const dnsAccountsOptions = () => ({ queryKey: keys.dnsAccounts, queryFn: () => ok(api.GET('/dns-accounts')) });

const DAY = 86_400;
/** Renewal starts about 30 days before the end, so less than this means that something is wrong or it is an own certificate. */
const SOON = 14;

export type Expiry = { state: 'pending' | 'failed' | 'expired' | 'expiring' | 'valid'; days: number };
/** `days` until it ends, negative once it is over. A failed renewal doesn't end a certificate that is still valid. */
export function expiryOf({ state, not_after }: Pick<Certificate, 'state' | 'not_after'>, now = Date.now() / 1000): Expiry {
  if (!not_after) return { state: state === 'pending' ? 'pending' : 'failed', days: 0 };
  const days = (not_after - now) / DAY;
  if (days < 0) return { state: 'expired', days: Math.min(-1, Math.ceil(days)) };
  return { state: days < SOON ? 'expiring' : 'valid', days: Math.floor(days) };
}

/** Domains one per line or separated by commas or spaces, each once. */
export const parseDomains = (text: string): string[] => [...new Set(text.split(/[\s,;]+/).map(cleanDomain).filter(Boolean))];

/** A site's own names, the redirected ones included. */
export const siteDomains = (config: Schemas['SiteConfig']) => [...config.domains, ...config.redirect_domains];

type Credential = { name: string; secret?: boolean; options?: string[] };
/** Same names as acme.ProviderFields on the server. */
export const PROVIDERS: Record<Provider, { title: string; fields: Credential[] }> = {
  cloudflare: { title: 'Cloudflare', fields: [{ name: 'token', secret: true }] },
  hetzner: { title: 'Hetzner', fields: [{ name: 'token', secret: true }] },
  digitalocean: { title: 'DigitalOcean', fields: [{ name: 'token', secret: true }] },
  gandi: { title: 'Gandi', fields: [{ name: 'token', secret: true }] },
  route53: { title: 'Amazon Route 53', fields: [{ name: 'access_key_id' }, { name: 'secret_access_key', secret: true }] },
  ovh: { title: 'OVHcloud', fields: [{ name: 'endpoint', options: ['ovh-eu', 'ovh-ca', 'ovh-us'] }, { name: 'application_key' }, { name: 'application_secret', secret: true }, { name: 'consumer_key', secret: true }] },
};
export const providerTitle = (id: string) => PROVIDERS[id as Provider]?.title ?? id;
