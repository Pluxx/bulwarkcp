import type { OperationId, Schemas } from '#lib/api/types.ts';
import { backUp, restart } from '#lib/features/sites/actions.ts';
import { messages } from '#lib/i18n/index.ts';
import { allowed, mayCall } from '#lib/session.svelte.ts';
import type { IconName } from '#lib/ui/icons.ts';
import { mayOpen, type NavItem } from './nav.ts';

/** Other words people search a section by. */
const words = messages('palette.words', {
  overview: 'dashboard home start', sites: 'domains websites php wordpress', files: 'file manager browser editor upload folders', docker: 'stacks containers compose apps', databases: 'mysql mariadb postgresql sql ldb', certificates: 'ssl tls https lets encrypt',
  backups: 'restore schedule snapshots', firewall: 'ports ip block', terminal: 'shell console ssh command line', security: 'report score', monitoring: 'metrics charts cpu processor memory disk load', system: 'server services nginx restart reboot',
  coding: 'coding claude code codex opencode antigravity google gemini mistral vibe pi ai workspace console tmux', agents: 'mcp approve changes assistant stop ai pause', users: 'people team roles', audit: 'history who', settings: 'general email report',
});
export const wordsOf = (id: NavItem['id']): string => words(id);

const t = messages('palette.places', {
  updates: 'Updates', updatesWords: 'packages upgrade apt security patches', components: 'Components', componentsWords: 'install php versions node redis frankenphp', processes: 'Processes', processesWords: 'cpu memory top load', ports: 'Ports', portsWords: 'listening network', benchmark: 'Benchmark', benchmarkWords: 'yabs slow speed test fio iperf geekbench disk network',
  studio: 'Studio of the agents', studioWords: 'coding waits tasks reviews today', cron: 'Cron of all sites', cronWords: 'cronjobs scheduled commands timer',
  alerts: 'Alerts', alertsWords: 'problems warnings', uptime: 'Uptime checks', uptimeWords: 'down reachable', channels: 'Notification channels', channelsWords: 'email telegram slack ntfy discord webhook alerts', dns: 'DNS accounts', dnsWords: 'wildcard cloudflare hetzner',
  targets: 'Backup targets', targetsWords: 's3 storage google drive onedrive cloud', trash: 'Trash', trashWords: 'deleted sites restore', features: 'Features', featuresWords: 'switch on off optional', access: 'Panel access', accessWords: 'host name address ip tunnel ssl', assistant: 'Assistant settings', assistantWords: 'ai key model tokens',
  invite: 'Invite a person', inviteWords: 'user add team', tokens: 'API tokens', tokensWords: 'key', drives: 'My cloud drives', drivesWords: 'google drive onedrive connect files', logCheck: 'Log check', logCheckWords: 'logs attacks errors sign-ins unusual', packages: 'Packages', packagesWords: 'llm module optional plugin ai provider', panelBackup: 'Backup of this panel', panelBackupWords: 'restore move server rebuild', attacks: 'Attack map', attacksWords: 'world countries flags origin hackers', ssh: 'SSH sign-in', sshWords: 'root password port key', vpn: 'VPN', vpnWords: 'wireguard phone laptop device tunnel secure wifi', time: 'Time and swap', timeWords: 'clock timezone ntp swap memory', log: 'System log', logWords: 'journal syslog kernel messages errors', held: 'Held packages', heldWords: 'hold pin version', disks: 'Disk health', disksWords: 'smart wear ssd failure', repair: 'Repair', repairWords: 'fix broken check files services rights', slow: 'Slow queries', slowWords: 'database sql performance', mail: 'Mail for sites', mailWords: 'smtp email send provider', quota: 'Storage limits', quotaWords: 'quota space disk', modules: 'Modules', modulesWords: 'scripts extend plugin mods minecraft star', history: 'History of settings', historyWords: 'changes undo go back earlier settings', jobs: 'Job history', jobsWords: 'log failed', about: 'About and changelog', aboutWords: 'version news release changes licence',
});
export type Place = { id: string; title: string; words: string; href: string; icon: IconName };
type Name = 'updates' | 'components' | 'processes' | 'ports' | 'benchmark' | 'cron' | 'studio' | 'alerts' | 'uptime' | 'channels' | 'dns' | 'targets' | 'trash' | 'features' | 'access' | 'assistant' | 'invite' | 'tokens' | 'drives' | 'jobs' | 'history' | 'logCheck' | 'packages' | 'modules' | 'panelBackup' | 'ssh' | 'vpn' | 'attacks' | 'time' | 'log' | 'held' | 'disks' | 'mail' | 'quota' | 'repair' | 'slow' | 'about';
const PLACES: { id: Name; href: string; icon: IconName; needs?: OperationId; /** Also found while its feature is off. */ always?: boolean }[] = [
  { id: 'updates', href: '/system/updates', icon: 'updates', needs: 'listPackages' },
  { id: 'components', href: '/system/components', icon: 'components', needs: 'getHardware' },
  { id: 'packages', href: '/system/components?tab=packages', icon: 'package', needs: 'listPacks' },
  { id: 'modules', href: '/system/components?tab=modules', icon: 'puzzle', needs: 'listModules' },
  { id: 'held', href: '/system/updates', icon: 'pin', needs: 'listHeldPackages' },
  { id: 'time', href: '/system/time', icon: 'clock-cog', needs: 'setTime' },
  { id: 'log', href: '/system/log', icon: 'logs', needs: 'readSystemLog' },
  { id: 'repair', href: '/system/repair', icon: 'wrench', needs: 'getRepair' },
  { id: 'slow', href: '/databases', icon: 'database', needs: 'getSlowQueries' },
  { id: 'mail', href: '/system/mail', icon: 'mail', needs: 'getMail' },
  { id: 'quota', href: '/system/storage-limits', icon: 'gauge', needs: 'getQuota' },
  { id: 'disks', href: '/monitoring/disks', icon: 'hard-drive', needs: 'listDiskHealth' },
  { id: 'ssh', href: '/security/ssh', icon: 'key', needs: 'getSsh' },
  { id: 'attacks', href: '/security/attacks', icon: 'map', needs: 'getAttacks', always: true },
  { id: 'vpn', href: '/security/vpn', icon: 'vpn', needs: 'getVpn' },
  { id: 'panelBackup', href: '/backups/panel', icon: 'archive', needs: 'getPanelBackup' },
  { id: 'processes', href: '/system/processes', icon: 'cpu', needs: 'listProcesses' },
  { id: 'ports', href: '/system/ports', icon: 'plug', needs: 'listPorts' },
  { id: 'benchmark', href: '/system/benchmark', icon: 'gauge', needs: 'listBenchmarks' },
  { id: 'cron', href: '/system/cron', icon: 'calendar-time', needs: 'getHardware' },
  { id: 'studio', href: '/coding/studio', icon: 'terminal-ai', needs: 'getStudio' },
  { id: 'alerts', href: '/monitoring/alerts', icon: 'bell', needs: 'getMetrics' },
  { id: 'uptime', href: '/monitoring/uptime', icon: 'heartbeat', needs: 'listUptime' },
  { id: 'logCheck', href: '/monitoring/log-check', icon: 'report-search', needs: 'getLogCheck' },
  { id: 'channels', href: '/monitoring/channels', icon: 'send', needs: 'listChannels' },
  { id: 'dns', href: '/certificates/dns-accounts', icon: 'world-cog', needs: 'listDnsAccounts' },
  { id: 'targets', href: '/backups/targets', icon: 'archive', needs: 'listBackupTargets' },
  { id: 'trash', href: '/sites/trash', icon: 'trash' },
  { id: 'features', href: '/settings/features', icon: 'toggle', needs: 'getSettings' },
  { id: 'access', href: '/settings/access', icon: 'lock', needs: 'getSettings' },
  { id: 'assistant', href: '/agents/settings', icon: 'sparkles', needs: 'askAssistant' },
  { id: 'invite', href: '/users?invite=1', icon: 'user-plus', needs: 'inviteUser' },
  { id: 'tokens', href: '/account/tokens', icon: 'api', needs: 'listTokens' },
  { id: 'drives', href: '/account/drives', icon: 'cloud', needs: 'listDrives' },
  { id: 'history', href: '/audit/history', icon: 'history', needs: 'listRevisions' },
  { id: 'jobs', href: '/jobs', icon: 'jobs' },
  { id: 'about', href: '/about', icon: 'info' },
];
/** Pages below the sections. They only show up in a search. */
export const places = (): Place[] =>
  PLACES.filter(({ href, needs, always }) => (!needs || (always ? mayCall : allowed)(needs)) && (needs !== 'askAssistant' || mayOpen(href)))
    .map(({ id, href, icon }) => ({ id, href, icon, title: t(id), words: t(`${id}Words`) }));

const p = messages('palette.site', {
  logs: 'Logs', logsWords: 'logs errors', traffic: 'Traffic', trafficWords: 'traffic requests visitors statistics', files: 'Files', filesWords: 'files editor upload', settings: 'Settings', settingsWords: 'php settings runtime redirects maintenance password nginx', restart: 'Restart', restartWords: 'restart', env: 'Variables', envWords: 'variables env environment', sftp: 'SFTP keys', sftpWords: 'sftp ssh', terminal: 'Terminal', terminalWords: 'terminal shell console ssh', copies: 'Copies', copiesWords: 'copies copy staging clone',
  backups: 'Backups', backupsWords: 'backups restore', backup: 'Back up now', backupWords: 'backups',
  deploy: 'Git deploy', deployWords: 'deploy git rollback', cron: 'Cron', cronWords: 'cron schedule', of: '{site}: {part}',
});
type PartName = 'logs' | 'traffic' | 'files' | 'settings' | 'restart' | 'deploy' | 'cron' | 'env' | 'sftp' | 'terminal' | 'copies' | 'backups' | 'backup';
const PARTS: { id: PartName; icon: IconName; needs: OperationId; kinds?: string[]; href?: (site: number) => string }[] = [
  { id: 'logs', icon: 'logs', needs: 'getSiteLogs' },
  { id: 'files', icon: 'folder', needs: 'listFiles' },
  { id: 'settings', icon: 'sliders', needs: 'updateSite' },
  { id: 'restart', icon: 'restart', needs: 'restartSite', kinds: ['php', 'app'] },
  { id: 'deploy', icon: 'git-branch', needs: 'getGitDeploy', kinds: ['php', 'app', 'static'] },
  { id: 'cron', icon: 'calendar-time', needs: 'listCron' },
  { id: 'backups', icon: 'archive', needs: 'getBackupPlan', href: (site) => `/backups?site=${site}` },
  { id: 'backup', icon: 'archive', needs: 'runBackup' },
  { id: 'env', icon: 'variable', needs: 'listEnv' },
  { id: 'sftp', icon: 'key', needs: 'listSshKeys' },
  { id: 'traffic', icon: 'chart', needs: 'getSiteRequests' },
  { id: 'terminal', icon: 'terminal', needs: 'openTerminal' },
  { id: 'copies', icon: 'copy', needs: 'cloneSite' },
];
const RUN: Partial<Record<PartName, (site: number) => unknown>> = { restart, backup: backUp };
const SHOWN_SITES = 5;
/** The rest of "back up now" and "sftp keys". */
const REST = ['up', 'now', 'key', 'keys'];
type SitePart = { id: string; title: string; icon: IconName; href?: string; run?: () => void };

/** What to do with a site: "shop" offers the site itself and its main parts, "shop logs" that part, and "logs" alone those of the first sites. */
export function siteParts(query: readonly string[], sites: readonly Schemas['SiteSummary'][]): { sites: SitePart[]; parts: SitePart[] } {
  const meant = (word: string) => PARTS.filter(({ id }) => word.length > 2 && p(`${id}Words`).split(' ').some((name) => name.startsWith(word)));
  const parts = new Set(query.flatMap(meant));
  const names = query.filter((word) => !meant(word).length && !(parts.size && REST.includes(word)));
  if (!query.length) return { sites: [], parts: [] };
  const found = sites.filter((site) => names.every((word) => `${site.domain} ${site.name}`.toLowerCase().includes(word)));
  const wanted = parts.size ? [...parts] : PARTS.slice(0, 4);
  const own = parts.size ? [] : found.slice(0, SHOWN_SITES).map((site): SitePart => ({ id: `site-${site.id}`, title: site.domain, icon: 'globe', href: `/sites/${site.id}` }));
  return { sites: own, parts: found.slice(0, parts.size ? SHOWN_SITES : 1).flatMap((site) =>
    wanted.filter(({ needs, kinds }) => allowed(needs) && (!kinds || kinds.includes(site.kind)) && (needs !== 'restartSite' || site.state !== 'suspended')).map(({ id, icon, href }): SitePart => ({
      id: `${id}-${site.id}`, title: p('of', { site: site.domain, part: p(id) }), icon,
      ...(RUN[id] ? { run: () => void RUN[id]!(site.id) } : { href: href?.(site.id) ?? `/sites/${site.id}/${id}` }),
    })),
  ) };
}
