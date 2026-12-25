import type { Schemas } from '#lib/api/types.ts';
import { messages } from '#lib/i18n/index.ts';
import { isCustomer } from '#lib/session.svelte.ts';
import { ENGINES, isInstalled } from '../databases/queries.ts';
import { hasAdmin, isPhp, type Draft, type Kind } from './draft.ts';
import { setupProblems, type AdminSetup } from './wordpress.ts';

const t = messages('sites.appCheck', {
  lower: 'TYPO3 takes at most 50 lowercase letters, digits and . _ @ -', classes: 'TYPO3 wants an uppercase and a lowercase letter, a digit and a special character.',
});

export type AppId = Schemas['AppInstall']['app'];
export type System = Schemas['System'];

type App = {
  name: string; kind: 'php' | 'static'; docroot: string;
  /** Has a MariaDB database, a title and an administrator, who signs in at `login`. */
  admin: boolean; login?: string;
  /** Oldest and newest PHP version. */
  php?: [string, string?];
  tool?: string;
};

/** The same facts as in internal/apps, which decides. WordPress has operations of its own. */
export const APPS: Record<AppId | 'wordpress', App> = {
  wordpress: { name: 'WordPress', kind: 'php', docroot: '.', admin: true, login: 'wp-login.php' },
  typo3: { name: 'TYPO3', kind: 'php', docroot: 'public', admin: true, login: 'typo3/', php: ['8.2', '8.5'], tool: 'composer' },
  drupal: { name: 'Drupal', kind: 'php', docroot: 'web', admin: true, login: 'user/login', php: ['8.3'], tool: 'composer' },
  symfony: { name: 'Symfony', kind: 'php', docroot: 'public', admin: false, php: ['8.2'], tool: 'composer' },
  astro: { name: 'Astro', kind: 'static', docroot: 'dist', admin: false, tool: 'node24' },
};
/** Those of the operation installApp. */
export const APP_IDS = (Object.keys(APPS) as (keyof typeof APPS)[]).filter((id) => id !== 'wordpress');
export const isApp = (kind: string): kind is keyof typeof APPS => kind in APPS;

const newer = (a: string, b: string) => a.localeCompare(b, undefined, { numeric: true }) >= 0;

/** The installed PHP versions that this kind of site runs with. */
export const phpFor = (kind: Kind, versions: readonly string[]) => {
  const [from, to] = (isApp(kind) && APPS[kind].php) || ['0'];
  return versions.filter((version) => newer(version, from) && (!to || newer(to, version)));
};

type Missing = Pick<Schemas['ComponentInfo'], 'id' | 'name'> & { cost?: string };
/** Components that the site lacks on this server. While the answer of the server is missing, nothing is. */
export function missingFor(kind: Kind, system: System | undefined, database: Draft['database'] = 'none'): Missing[] {
  if (!system) return [];
  const tool = isApp(kind) ? APPS[kind].tool : undefined;
  const engine = hasAdmin(kind) ? 'mariadb' : database;
  // Customers are not told which tools the server has; it answers itself when one is missing.
  const hasTool = !tool || isCustomer() || (tool === 'node24' ? system.node_versions.some((version) => newer(version, '22')) : isInstalled(system, tool));
  return [
    ...(isPhp(kind) && !phpFor(kind, system.php_versions).length ? ['php8.4'] : []),
    ...(hasTool ? [] : [tool]),
    ...(engine === 'none' || isInstalled(system, engine) ? [] : [engine]),
  ].map((id) => {
    const found = system.components.find((component) => component.id === id);
    return { ...found, id, name: found?.name || ((ENGINES as Record<string, string>)[id] ?? id) };
  });
}

/** What the server would refuse, by field. */
export function appProblems(id: keyof typeof APPS, setup: AdminSetup): Partial<Record<keyof AdminSetup, string | false>> {
  if (!APPS[id].admin) return {};
  const problems = setupProblems(setup);
  if (id !== 'typo3') return problems;
  const { admin_user: user, admin_password: password } = setup;
  return {
    ...problems,
    admin_user: problems.admin_user || ((user.length > 50 || user !== user.toLowerCase()) && t('lower')),
    admin_password: problems.admin_password || (![/\p{Lu}/u, /\p{Ll}/u, /\p{Nd}/u, /[^\p{Lu}\p{Ll}\p{Nd}]/u].every((kind) => kind.test(password)) && t('classes')),
  };
}

export const appSetup = (id: AppId, setup: AdminSetup, webapp: boolean): Schemas['AppSetup'] => (APPS[id].admin ? { ...setup } : id === 'symfony' ? { webapp } : {});
