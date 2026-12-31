import type { QueryKey } from '@tanstack/svelte-query';
import { keys } from '../keys.ts';
import type { BcpEvent } from './types.ts';

/** The attack map waits for the end of these: they load its list of countries. */
const listsCountries = ({ kind, state }: { kind: string; state: string }) => ['feature.set', 'countries.sync'].includes(kind) && ['done', 'failed'].includes(state);

/** Which cached data an event makes stale. "metrics" and "job.log" carry their data themselves. */
export function staleKeys(event: BcpEvent): QueryKey[] {
  const site = event.site_id ? keys.sites.one(event.site_id) : undefined;
  switch (event.type) {
    case 'job':
      // A finished feature switch changes the navigation in every tab.
      return [keys.jobs.all, keys.dashboard, ...(event.data?.kind === 'feature.set' ? [keys.session, keys.features] : []), ...(event.data?.kind.startsWith('logs.') ? [keys.logCheck] : []), ...(event.data && listsCountries(event.data) ? [keys.attacks.all] : []), ...(event.data?.kind.startsWith('panel.') && event.data.state !== 'running' ? [keys.panelBackup.all, keys.panelRebuild] : []), ...(event.data?.kind === 'backup.check' ? [keys.backupTargets] : []), ...(event.data?.kind.startsWith('vpn.') ? [keys.vpn] : []), ...(event.data?.kind === 'coding.review' ? [keys.studio] : [])];
    case 'site':
      return [keys.sites.list(false), keys.sites.list(true), keys.containerApps, site ?? (event.data?.id ? keys.sites.one(event.data.id) : keys.sites.all), keys.dashboard];
    case 'stack':
      return [keys.stacks.all, keys.containerApps, keys.dashboard];
    case 'database':
      return [keys.databases.all, keys.dashboard];
    case 'certificate':
      return [keys.certificates, keys.sites.all, keys.dashboard];
    case 'alert':
      return [keys.alerts.all, keys.uptime, keys.dashboard];
    case 'firewall':
      return [keys.firewall, keys.blocks];
    case 'change_set':
      return [keys.changeSets.all, keys.agents.all];
    case 'dns-records':
      return [keys.dnsRecords];
    case 'coding':
      return [keys.coding, keys.boards.all];
    case 'system':
      // One step of the setup after a return, which can be dozens in a row.
      if (event.data?.rebuild) return [keys.panelRebuild];
      return [keys.system.all, keys.security, keys.settings, keys.entrance, keys.ai.settings, keys.ai.conversations, keys.logCheck, keys.agents.all, keys.changeSets.all, keys.features, keys.session, keys.metrics.catalog, keys.dashboard];
    case 'resync':
      return [[]];
    default:
      return [];
  }
}
