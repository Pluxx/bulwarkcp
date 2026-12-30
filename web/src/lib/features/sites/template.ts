import type { Schemas } from '#lib/api/types.ts';

type Config = Schemas['SiteConfig'];

/** What fits any site of the same kind. Domains, folders, passwords, allowed addresses, own nginx rules and commands belong to one site. */
const SHARED = [
  'php', 'upload_mb', 'streaming', 'https_redirect', 'deny_ips', 'rate_limit_rps', 'login_limit', 'login_paths', 'php_per_visitor', 'hotlink_protection', 'memcached_mb', 'redis_mb', 'performance', 'page_cache', 'mail',
] as const satisfies readonly (keyof Config)[];

export function withTemplate(config: Config, like: Config | undefined): Config {
  if (like?.kind !== config.kind) return config;
  return { ...config, ...Object.fromEntries(SHARED.filter((key) => like[key] !== undefined).map((key) => [key, like[key]])) };
}
