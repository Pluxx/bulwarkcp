import type { Schemas } from '#lib/api/types.ts';
import { APPS, appSetup, isApp } from './apps.ts';
import { newSetup, type AdminSetup } from './wordpress.ts';

type SiteConfig = Schemas['SiteConfig'];
/** What a new site can be: the kinds of the API plus the apps that the panel installs. */
export type Kind = SiteConfig['kind'] | keyof typeof APPS | /** An app in a container, made by a call of its own, see features/apps. */ 'go';

export type Draft = {
  kind: Kind;
  domain: string;
  www: boolean;
  name: string;
  php: string;
  docroot: string;
  frontController: boolean;
  command: string;
  port: number | null;
  database: 'none' | NonNullable<Schemas['SiteCreate']['database']>;
  certificate: boolean;
  /** Title and administrator of a new WordPress, TYPO3 or Drupal. */
  setup: AdminSetup;
  /** Symfony with the packages of a classic website. */
  webapp: boolean;
  limits: Schemas['Limits'];
};

export const newDraft = (setup = newSetup()): Draft => ({
  kind: 'php', domain: '', www: true, name: '', php: '', docroot: 'public', frontController: true, command: '', port: 3000, database: 'none', certificate: true, setup, webapp: true,
  limits: { memory_mb: 512, cpu_percent: 100, tasks: 128 }, // as in internal/siteconf
});

export const isPhp = (kind: Kind) => kind === 'php' || (isApp(kind) && APPS[kind].kind === 'php');
/** Has a title and an administrator, and always a MariaDB database. */
export const hasAdmin = (kind: Kind) => isApp(kind) && APPS[kind].admin;

/** Forgives what people paste: "https://Example.com/" becomes "example.com". */
export const cleanDomain = (input: string) => input.trim().toLowerCase().replace(/^[a-z]+:\/\//, '').replace(/[/?#].*$/, '').replace(/\.$/, '');

export const isDomain = (domain: string) =>
  domain.length <= 253 && /^(\*\.)?([\p{L}\p{N}]([\p{L}\p{N}-]{0,61}[\p{L}\p{N}])?\.)+[\p{L}\p{N}]([\p{L}\p{N}-]{0,61}[\p{L}\p{N}])?$/u.test(domain) && !/^[\d.]+$/.test(domain);

/** "www.my-shop.example.com" becomes "myshop": the system user allows only a-z and 0-9, and starts with a letter. */
export function suggestName(domain: string, taken: readonly string[] = []): string {
  const labels = cleanDomain(domain).replace(/^(\*\.)?(www\.)?/, '').split('.');
  const base = labels.map((label) => label.normalize('NFD').replace(/[^a-z0-9]/g, '').replace(/^\d+/, '').slice(0, 24)).find(Boolean);
  if (!base) return '';
  let name = base;
  for (let n = 2; taken.includes(name); n++) name = base.slice(0, 24 - String(n).length) + n;
  return name;
}

/** Splits a command like a shell does, with quotes but without any expansion. */
export function splitCommand(text: string): string[] {
  const words: string[] = [];
  let word: string | undefined;
  let quote = '';
  for (const char of text.trim()) {
    if (quote) {
      if (char === quote) quote = '';
      else word += char;
    } else if (char === '"' || char === "'") {
      quote = char;
      word ??= '';
    } else if (/\s/.test(char)) {
      if (word !== undefined) words.push(word);
      word = undefined;
    } else word = (word ?? '') + char;
  }
  if (word !== undefined) words.push(word);
  return words;
}

/** The inverse of splitCommand. */
export const joinCommand = (words: readonly string[]) =>
  words.map((word) => (/^[^\s'"]+$/.test(word) ? word : `'${word.split("'").join(`'"'"'`)}'`)).join(' ');

/** Its certificate needs a DNS account, so it cannot come with the site. */
export const isWildcard = (domain: string) => domain.startsWith('*.');

/** An apex domain also gets its www name; a subdomain rarely has one. */
export const hasWww = (domain: string) => domain.split('.').length === 2;

export function toRequest(draft: Draft): Schemas['SiteCreate'] {
  const domain = cleanDomain(draft.domain);
  const app = isApp(draft.kind) ? draft.kind : undefined;
  const kind = isApp(draft.kind) ? APPS[draft.kind].kind : draft.kind === 'go' ? 'proxy' : draft.kind;
  return {
    name: draft.name,
    certificate: draft.certificate && !isWildcard(domain),
    ...(draft.database !== 'none' && { database: draft.database }),
    ...(hasAdmin(draft.kind) && { database: 'mariadb' as const }),
    ...(app && { app, ...(app === 'wordpress' ? { wordpress: { ...draft.setup } } : { setup: appSetup(app, draft.setup, draft.webapp) }) }),
    config: {
      kind,
      domains: [domain],
      redirect_domains: draft.www && hasWww(domain) ? [`www.${domain}`] : [],
      docroot: app ? APPS[app].docroot : kind === 'proxy' ? '' : draft.docroot.trim(),
      php_version: isPhp(draft.kind) ? draft.php : '',
      // zeros: the server fills in its defaults
      php: { memory_mb: 0, upload_mb: 0, max_execution_s: 0, max_children: 0, display_errors: false },
      limits: kind === 'proxy' ? { memory_mb: 0, cpu_percent: 0, tasks: 0 } : { ...draft.limits },
      front_controller: kind === 'php' && (!!app || draft.frontController),
      command: kind === 'app' ? splitCommand(draft.command) : [],
      port: kind === 'app' || kind === 'proxy' ? (draft.port ?? 0) : 0,
      https_redirect: true,
      hsts: false,
      maintenance: false,
      lock_code: false,
      writable_paths: [],
      allow_ips: [],
      deny_ips: [],
      rate_limit_rps: 0,
      hotlink_protection: false,
      redirects: [],
      snippet: '',
      memcached_mb: 0,
      redis_mb: 0,
      basic_auth_users: [],
    },
  };
}
