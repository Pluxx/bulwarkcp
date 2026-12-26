import type { Schemas } from '#lib/api/types.ts';
import { messages } from '#lib/i18n/index.ts';
import { isZone } from '#lib/zones.ts';
import { cleanDomain, isDomain, joinCommand, splitCommand } from '../draft.ts';
import type { SiteConfig } from '../site.ts';

/** The config as the form holds it: lists as text, one entry per line, and the command as one line. */
export type SettingsDraft = Omit<SiteConfig, 'domains' | 'redirect_domains' | 'allow_ips' | 'deny_ips' | 'writable_paths' | 'command' | 'basic_auth_users' | 'page_cache' | 'login_paths'> & {
  domains: string; redirect_domains: string; allow_ips: string; deny_ips: string; writable_paths: string; login_paths: string; command: string;
  page_cache?: Omit<PageCache, 'exclude'> & { exclude: string };
};
type PageCache = Schemas['PageCache'];

export type Runtime = 'fpm' | 'frankenphp';

export const linesOf = (text: string) => text.split('\n').map((line) => line.trim()).filter(Boolean);

const LITTLE_CACHE: PageCache = { enabled: true, seconds: 300, disk_mb: 256, exclude: [] };
const cacheDraft = (cache: PageCache) => ({ ...cache, exclude: cache.exclude.join('\n') });
/** Off means as it is stored, so half-typed values don't stay behind in hidden fields. */
export function switchPageCache(on: boolean, { page_cache: stored }: SiteConfig): SettingsDraft['page_cache'] {
  if (on) return cacheDraft({ ...(stored ?? LITTLE_CACHE), enabled: true });
  return stored && cacheDraft({ ...stored, enabled: false });
}

export function toDraft({ basic_auth_users: _, page_cache, ...config }: SiteConfig): SettingsDraft {
  const lines = (list: string[]) => list.join('\n');
  return {
    ...config, php: { ...config.php }, limits: { ...config.limits }, redirects: config.redirects.map((redirect) => ({ ...redirect })), command: joinCommand(config.command),
    domains: lines(config.domains), redirect_domains: lines(config.redirect_domains), allow_ips: lines(config.allow_ips), deny_ips: lines(config.deny_ips), writable_paths: lines(config.writable_paths), login_paths: lines(config.login_paths ?? []),
    ...(page_cache && { page_cache: cacheDraft(page_cache) }),
  };
}

/** `users` only completes the shape: the server keeps logins apart and ignores them here. */
export function toConfig({ page_cache: cache, performance, mail, login_limit, login_paths, php_per_visitor, ...draft }: SettingsDraft, users: string[]): SiteConfig {
  const number = (value: number | null | undefined) => Number(value ?? 0);
  const { runtime, worker_script, workers, timezone, max_input_vars, session_minutes, opcache, ...php } = draft.php;
  // What is left at its default isn't sent.
  const more = { ...(timezone?.trim() && { timezone: timezone.trim() }), ...(number(max_input_vars) && { max_input_vars: number(max_input_vars) }), ...(number(session_minutes) && { session_minutes: number(session_minutes) }), ...(opcache === false && { opcache }) };
  const script = worker_script?.trim();
  return {
    ...draft, php: { ...php, ...more, ...(runtime === 'frankenphp' && { runtime, ...(script && { worker_script: script, workers: number(workers) }) }) }, command: splitCommand(draft.command), basic_auth_users: users,
    domains: linesOf(draft.domains).map(cleanDomain), redirect_domains: linesOf(draft.redirect_domains).map(cleanDomain),
    allow_ips: linesOf(draft.allow_ips), deny_ips: linesOf(draft.deny_ips), writable_paths: linesOf(draft.writable_paths),
    redirects: draft.redirects.filter(({ from, to }) => from.trim() || to.trim()).map(({ from, to, code }) => ({ from: from.trim(), to: to.trim(), code })),
    port: number(draft.port), rate_limit_rps: number(draft.rate_limit_rps), memcached_mb: number(draft.memcached_mb), redis_mb: number(draft.redis_mb),
    // Nothing at all means that nobody has decided yet: the security report then offers a limit.
    ...((login_limit !== undefined || login_paths.trim()) && { login_limit: number(login_limit), login_paths: linesOf(login_paths) }), ...(number(php_per_visitor) && { php_per_visitor: number(php_per_visitor) }),
    ...(performance === 'fast' && { performance }), ...(mail && { mail }),
    ...(cache && { page_cache: { enabled: cache.enabled, seconds: number(cache.seconds), disk_mb: number(cache.disk_mb), exclude: linesOf(cache.exclude) } }),
  };
}

/** The server counts redirects without the empty rows, which are not sent. */
export function fieldInDraft({ redirects }: Pick<SettingsDraft, 'redirects'>, field: string): string {
  const [, index, part] = /^redirects\.(\d+)\.(.+)$/.exec(field) ?? [];
  if (index === undefined) return field;
  const sent = redirects.flatMap(({ from, to }, row) => (from.trim() || to.trim() ? [row] : []));
  return `redirects.${sent[Number(index)] ?? index}.${part}`;
}

/** Each runtime has its own PHP versions; the worker belongs to FrankenPHP. */
export const useRuntime = (draft: SettingsDraft, runtime: Runtime, version: string): SettingsDraft => ({
  ...draft, php_version: version, php: { ...draft.php, runtime, worker_script: undefined, workers: undefined },
});

export const sameConfig = (a: SiteConfig, b: SiteConfig) => JSON.stringify(toConfig(toDraft(a), [])) === JSON.stringify(toConfig(toDraft(b), []));
export const isChanged = (draft: SettingsDraft, config: SiteConfig) => JSON.stringify(toConfig(draft, [])) !== JSON.stringify(toConfig(toDraft(config), []));

/** Limits of the server, by name of the field. */
export const RANGES = {
  'php.memory_mb': [32, 4096], 'php.upload_mb': [1, 4096], 'php.max_execution_s': [5, 3600], 'php.max_children': [1, 200], 'php.workers': [1, 200], 'php.max_input_vars': [0, 100_000], 'php.session_minutes': [0, 525_600],
  'limits.memory_mb': [64, 262_144], 'limits.cpu_percent': [5, 6400], 'limits.tasks': [16, 8192], port: [1024, 65_535], rate_limit_rps: [0, 10_000], login_limit: [0, 1000], php_per_visitor: [0, 1000], memcached_mb: [0, 4096], redis_mb: [0, 16_384],
  'page_cache.seconds': [1, 86_400], 'page_cache.disk_mb': [10, 10_240],
} as const satisfies Record<string, readonly [number, number]>;
export type RangeField = keyof typeof RANGES;

const t = messages('sites.settingsErrors', {
  range: 'Enter a whole number from {min} to {max}.', noDomain: 'Enter at least one domain.', domain: '“{name}” is not a domain such as example.com.', twice: '“{name}” is entered twice.', php: 'Choose a PHP version.', zone: 'Choose a time zone from the list, such as Europe/Berlin.', command: 'Enter the command that starts the app.',
  noLogin: 'Enter at least one path where people sign in, such as /login.', worker: 'Enter a PHP file inside the public folder, such as index.php.',
  address: '“{name}” is not an IP address or network such as 203.0.113.0/24.', path: '“{name}” has to be a folder inside the site’s files, without a leading slash.', tooMany: 'Enter at most {max} paths.', urlPath: '“{name}” is not a path such as /members.', from: 'Start the old address with a slash, e.g. /old-page.', to: 'Enter a path that starts with a slash, or a full address with https://.',
});

const isAddress = (text: string) => {
  const [address = '', bits, ...rest] = text.split('/');
  const v4 = /^(?:(?:25[0-5]|2[0-4]\d|1?\d?\d)(?:\.(?!$)|$)){4}$/.test(address);
  const v6 = !v4 && address.includes(':') && /^[\da-f:.]+$/i.test(address);
  return (v4 || v6) && !rest.length && (bits === undefined || (/^\d{1,3}$/.test(bits) && Number(bits) <= (v4 ? 32 : 128)));
};
const isWorker = (path: string) => isInside(path) && /^[^"'\\$%;{}`*?#]+\.php$/.test(path) && !/(?:^|\/)\.|\.php\/|\/\//.test(path);
const isUrlPath = (path: string) => /^\/[\w.~/%+@-]{0,499}$/.test(path);
const MAX_EXCLUDED = 50;
const MAX_LOGINS = 20;
const isInside = (path: string) => !path.startsWith('/') && !path.split('/').includes('..');

/** Problems by field name, found before anything is sent. The server checks everything again. */
export function problemsOf(draft: SettingsDraft): Record<string, string | false> {
  const config = toConfig(draft, []);
  const names = [...config.domains, ...config.redirect_domains];
  const wrong = (list: string[], good: (item: string) => boolean, key: 'domain' | 'address' | 'path' | 'urlPath') => {
    const name = list.find((item) => !good(item));
    return name !== undefined && t(key, { name });
  };
  const twice = names.find((name, i) => names.indexOf(name) !== i);
  const cache = config.page_cache;
  const worker = config.kind === 'php' && draft.php.runtime === 'frankenphp' && draft.php.worker_script !== undefined;
  const values: Partial<Record<RangeField, number>> = {
    ...(config.kind === 'php' && { 'php.memory_mb': draft.php.memory_mb, 'php.upload_mb': draft.php.upload_mb, 'php.max_execution_s': draft.php.max_execution_s, 'php.max_children': draft.php.max_children, 'php.max_input_vars': draft.php.max_input_vars ?? 0, 'php.session_minutes': draft.php.session_minutes ?? 0 }),
    ...(worker && { 'php.workers': draft.php.workers }),
    ...((config.kind === 'app' || config.kind === 'proxy') && { port: draft.port }),
    ...(config.kind !== 'proxy' && { 'limits.memory_mb': draft.limits.memory_mb, 'limits.cpu_percent': draft.limits.cpu_percent, 'limits.tasks': draft.limits.tasks }),
    ...(cache?.enabled && { 'page_cache.seconds': cache.seconds, 'page_cache.disk_mb': cache.disk_mb }),
    rate_limit_rps: config.rate_limit_rps, login_limit: config.login_limit ?? 0, php_per_visitor: config.php_per_visitor ?? 0, memcached_mb: config.memcached_mb, redis_mb: config.redis_mb,
  };
  const ranges = Object.fromEntries((Object.entries(values) as [RangeField, number][]).map(([field, value]) => {
    const [min, max] = field === 'php.workers' ? [1, Math.max(1, draft.php.max_children)] : RANGES[field];
    return [field, !(Number.isInteger(value) && value >= min && value <= max) && t('range', { min, max })];
  }));
  const logins = config.login_paths ?? [];
  const redirects = Object.fromEntries(draft.redirects.flatMap(({ from, to }, i) => (from.trim() || to.trim() ? [
    [`redirects.${i}.from`, !/^\/[^\s"';{}]*$/.test(from.trim()) && t('from')],
    [`redirects.${i}.to`, !/^(?:\/(?!\/)|https?:\/\/[^/])[^\s"';{}]*$/.test(to.trim()) && t('to')],
  ] : [])));
  return {
    ...ranges, ...redirects,
    domains: (!config.domains.length && t('noDomain')) || wrong(config.domains, isDomain, 'domain') || (twice !== undefined && t('twice', { name: twice })),
    redirect_domains: wrong(config.redirect_domains, isDomain, 'domain'),
    php_version: config.kind === 'php' && !config.php_version && t('php'),
    'php.timezone': config.kind === 'php' && !!config.php.timezone && !isZone(config.php.timezone) && t('zone'),
    'php.worker_script': worker && !isWorker(draft.php.worker_script?.trim() ?? '') && t('worker'),
    command: config.kind === 'app' && !config.command.length && t('command'),
    docroot: (config.kind === 'php' || config.kind === 'static') && !isInside(config.docroot) && t('path', { name: config.docroot }),
    'page_cache.exclude': !!cache?.enabled && ((cache.exclude.length > MAX_EXCLUDED && t('tooMany', { max: MAX_EXCLUDED })) || wrong(cache.exclude, isUrlPath, 'urlPath')),
    login_paths: (!!config.login_limit && !logins.length && t('noLogin')) || (logins.length > MAX_LOGINS && t('tooMany', { max: MAX_LOGINS })) || wrong(logins, isUrlPath, 'urlPath'),
    writable_paths: config.lock_code && wrong(config.writable_paths, isInside, 'path'),
    allow_ips: wrong(config.allow_ips, isAddress, 'address'),
    deny_ips: wrong(config.deny_ips, isAddress, 'address'),
  };
}

type Suggested = Schemas['SuggestedLimits'];
/** Fills in the fields; saving stays up to the person. */
export function fillSuggested(draft: SettingsDraft, { memory_mb, cpu_percent, max_children }: Suggested): void {
  Object.assign(draft.limits, { memory_mb, cpu_percent });
  if (draft.kind === 'php') draft.php.max_children = max_children;
}
export const isSuggested = (draft: SettingsDraft, { memory_mb, cpu_percent, max_children }: Suggested) =>
  draft.limits.memory_mb === memory_mb && draft.limits.cpu_percent === cpu_percent && (draft.kind !== 'php' || draft.php.max_children === max_children);

/** Files that differ. */
export const changedFiles = ({ files }: Schemas['SitePreview']) => files.filter(({ current, next }) => current !== next);
