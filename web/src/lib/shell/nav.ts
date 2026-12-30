import type { FeatureName, OperationId } from '#lib/api/types.ts';
import { messages } from '#lib/i18n/index.ts';
import { allowed, can, feature } from '#lib/session.svelte.ts';
import type { IconName } from '#lib/ui/icons.ts';

const t = messages('nav', {
  overview: 'Overview', sites: 'Sites', files: 'Files', docker: 'Docker', databases: 'Databases', certificates: 'Certificates', backups: 'Backups', firewall: 'Firewall', terminal: 'Terminal',
  security: 'Security', monitoring: 'Monitoring', system: 'System', coding: 'Agents', agents: 'AI access', users: 'Users', audit: 'Audit log', settings: 'Settings',
});

const groupName = messages('nav.groups', { hosting: 'Hosting', server: 'Server', admin: 'Administration' });

/** `label` is missing for the overview, which stands alone. */
type NavGroup = { label?: string; items: NavItem[] };
export type NavItem = { id: Parameters<typeof t>[0]; href: string; label: string; icon: IconName };
type Entry = Omit<NavItem, 'label'> & { needs?: OperationId; anyFeature?: FeatureName[]; /** While this is off, whoever can switch it on sees the entry as well. */ offers?: FeatureName };

const HOME: Entry[] = [{ id: 'overview', href: '/', icon: 'layout-dashboard' }];
const HOSTING: Entry[] = [
  { id: 'sites', href: '/sites', icon: 'globe' },
  { id: 'files', href: '/files', icon: 'folder', needs: 'listFiles' },
  { id: 'docker', href: '/docker', icon: 'docker', needs: 'listStacks' },
  { id: 'databases', href: '/databases', icon: 'database', needs: 'listDatabases' },
  { id: 'certificates', href: '/certificates', icon: 'certificate' },
  { id: 'backups', href: '/backups', icon: 'archive', needs: 'getBackupPlan' },
];
const SERVER: Entry[] = [
  { id: 'firewall', href: '/firewall', icon: 'flame', needs: 'getFirewall' },
  { id: 'terminal', href: '/terminal', icon: 'terminal', needs: 'openTerminal', offers: 'terminal' },
  { id: 'coding', href: '/coding', icon: 'terminal-ai', needs: 'getCoding', offers: 'coding' },
  { id: 'security', href: '/security', icon: 'shield', needs: 'getSecurityReport' },
  { id: 'monitoring', href: '/monitoring', icon: 'activity', needs: 'getMetrics' },
  { id: 'system', href: '/system', icon: 'server', needs: 'getHardware' },
];
const ADMIN: Entry[] = [
  { id: 'agents', href: '/agents', icon: 'bot', needs: 'listChangeSets', anyFeature: ['agents', 'assistant'] },
  { id: 'users', href: '/users', icon: 'users', needs: 'listUsers' },
  { id: 'audit', href: '/audit', icon: 'clipboard-list', needs: 'listAudit' },
  { id: 'settings', href: '/settings', icon: 'settings', needs: 'getSettings' },
];

const visible = ({ needs, anyFeature, offers }: Entry) => {
  if (anyFeature) return can('developer') && anyFeature.some(feature);
  return !needs || allowed(needs) || (offers !== undefined && !feature(offers) && allowed('setFeature'));
};
const build = (entries: Entry[]): NavItem[] => entries.filter(visible).map(({ id, href, icon }) => ({ id, href, icon, label: t(id) }));

/** Sections the signed-in user may open, by group. Reactive: read it in $derived or a template. */
export const navigation = (): NavGroup[] =>
  [{ items: build(HOME) }, { label: groupName('hosting'), items: build(HOSTING) }, { label: groupName('server'), items: build(SERVER) }, { label: groupName('admin'), items: build(ADMIN) }].filter(({ items }) => items.length);

export const isCurrent = (href: string, path: string) => (href === '/' ? path === '/' : path === href || path.startsWith(`${href}/`));

/** May the signed-in user open the section this path belongs to? */
export function mayOpen(path: string): boolean {
  const { pathname } = new URL(path, location.origin);
  return [...HOME, ...HOSTING, ...SERVER, ...ADMIN].some((entry) => isCurrent(entry.href, pathname) && visible(entry));
}
