<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Menu, { type MenuItem } from '#lib/ui/Menu.svelte';
  import { backUp, clearPageCache, findWordPress, moveToTrash, restart, restore, resume, scan, suspend } from './actions.ts';
  import { hasProcess, mainDomain, siteUrl, type Site } from './site.ts';
  import DeleteApp from '../apps/DeleteApp.svelte';
  import AppDialog from './AppDialog.svelte';
  import WordPressDialog from './WordPressDialog.svelte';

  const t = messages('sites.header', {
    open: 'Open site', restart: 'Restart', suspend: 'Suspend', resume: 'Bring online', restore: 'Restore', more: 'More actions', newTab: 'opens in a new tab',
    backup: 'Back up now', scan: 'Scan for malicious files', copy: 'Copy this site', wordpress: 'Install WordPress', app: 'Install an app', find: 'Look for WordPress', clear: 'Clear cache', trash: 'Move to trash', deleteApp: 'Delete app',
  });
  let { site }: { site: Site } = $props();
  let opened = $state<'wordpress' | 'app' | 'delete'>();
  const url = $derived(siteUrl(site));
  const target = $derived({ id: site.id, name: site.name, domain: mainDomain(site) });
  const trashed = $derived(site.state === 'trashed');
  const suspended = $derived(site.state === 'suspended');
  const installable = $derived(!suspended && !/^current(\/|$)/.test(site.config.docroot));
  const items = $derived<MenuItem[]>([
    ...(allowed('runBackup') && !site.container_app ? [{ label: t('backup'), icon: 'archive' as const, run: () => void backUp(site.id) }] : []),
    ...(allowed('clearPageCache') && site.config.page_cache?.enabled ? [{ label: t('clear'), icon: 'eraser' as const, run: () => void clearPageCache(site.id) }] : []),
    ...(allowed('scanSite') && site.config.kind !== 'proxy' ? [{ label: t('scan'), icon: 'shield-search' as const, run: () => void scan(site.id) }] : []),
    ...(allowed('cloneSite') && !site.container_app ? [{ label: t('copy'), icon: 'copy' as const, href: `/sites/${site.id}/copies` }] : []),
    ...(allowed('installWordPress') && installable && site.config.kind === 'php' ? [{ label: t('wordpress'), icon: 'brand-wordpress' as const, run: () => void (opened = 'wordpress') }] : []),
    ...(allowed('installApp') && installable && (site.config.kind === 'php' || site.config.kind === 'static') ? [{ label: t('app'), icon: 'download' as const, run: () => void (opened = 'app') }] : []),
    ...(allowed('updateWordPress') && installable && site.config.kind === 'php' && !site.app ? [{ label: t('find'), icon: 'search' as const, run: () => void findWordPress(site.id) }] : []),
    ...(allowed('suspendSite') && !suspended ? [{ label: t('suspend'), icon: 'pause' as const, run: () => void suspend(target), separated: true }] : []),
    ...(allowed('deleteApp') && site.container_app ? [{ label: t('deleteApp'), icon: 'trash' as const, run: () => void (opened = 'delete'), danger: true }] : []),
    ...(allowed('trashSite') && !site.container_app ? [{ label: t('trash'), icon: 'trash' as const, run: () => void moveToTrash(target), danger: true }] : []),
  ]);
</script>

{#if trashed}
  {#if allowed('restoreSite')}<button type="button" class="btn btn-sm btn-primary" onclick={() => restore(site.id)}><Icon name="rotate-ccw" />{t('restore')}</button>{/if}
{:else}
  {#if suspended && allowed('resumeSite')}<button type="button" class="btn btn-sm btn-primary" onclick={() => resume(site.id)}><Icon name="play" />{t('resume')}</button>{/if}
  {#if url && site.state !== 'pending'}<a class="btn btn-sm" href={url} target="_blank" rel="noreferrer">{t('open')}<Icon name="external-link" /><span class="sr-only">({t('newTab')})</span></a>{/if}
  {#if hasProcess(site.config.kind) && !suspended && allowed('restartSite')}<button type="button" class="btn btn-sm" onclick={() => restart(site.id)}><Icon name="restart" />{t('restart')}</button>{/if}
  {#if items.length}<Menu label={t('more')} {items} class="btn btn-sm btn-icon" />{/if}
{/if}
{#if opened === 'wordpress'}<WordPressDialog id={site.id} onclose={() => (opened = undefined)} />{/if}
{#if opened === 'app'}<AppDialog {site} onclose={() => (opened = undefined)} />{/if}
{#if opened === 'delete'}<DeleteApp siteId={site.id} name={site.name} onclose={() => (opened = undefined)} />{/if}
