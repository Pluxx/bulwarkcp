<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { run } from '../actions.ts';
  import { sortExtensions } from './packages.ts';

  const t = messages('sites.extensions', {
    title: 'Plugins and themes', about: 'Delete what the site does not use: a plugin that is off can still be attacked. Switch a plugin off before you delete it.', look: 'Look now', checked: 'Last look:', updates: 'Install all updates', updatesTitle: 'Install all updates?', updatesBody: 'This updates all plugins and themes and WordPress itself, also to a new main version.', updatesAction: 'Install',
    name: 'Name', version: 'Version', state: 'State', holes: 'Known holes', actions: 'Actions', plugin: 'Plugin', theme: 'Theme', active: 'Active', inactive: 'Off', update: 'Update to {version}', hole: 'one known hole|{count} known holes', none: 'None',
    on: 'Switch on', off: 'Switch off', onOf: 'Switch on {name}', offOf: 'Switch off {name}', remove: 'Delete {name}', removeTitle: 'Delete {name}?', removePlugin: 'Its files are deleted from the site, and it cleans up its data in the database if it can. To use it again, install it in WordPress.', removeTheme: 'Its files are deleted from the site. If the active theme builds on it, the site stops working.', removeAction: 'Delete',
    never: 'The panel has not looked at this WordPress yet', empty: 'No plugins or themes found',
    data: 'Vulnerability data by', defiant: 'Wordfence (Defiant)', cve: 'CVE by', mitre: 'MITRE', newTab: '(opens in a new tab)',
  });
  type Extension = Schemas['WordPressExtension'];
  let { siteId }: { siteId: number } = $props();
  const params = $derived({ params: { path: { site_id: siteId } } });
  const query = createQuery(() => ({ queryKey: keys.sites.sub(siteId, 'wordpress-extensions'), queryFn: () => ok(api.GET('/sites/{site_id}/wordpress/extensions', params)) }));
  const mayChange = allowed('changeWordPressExtension');
  const change = (body: Schemas['WordPressExtensionChange']) => run(ok(api.POST('/sites/{site_id}/wordpress/extensions', { ...params, body })));
  const look = () => change({ action: 'look' });
  async function update() {
    if (!(await confirmAction({ title: t('updatesTitle'), body: t('updatesBody'), action: t('updatesAction') }))) return;
    await run(ok(api.POST('/sites/{site_id}/wordpress/updates', { ...params, body: { install: 'all' } })), { log: true });
  }
  async function remove({ kind, slug, name }: Extension) {
    if (await confirmAction({ title: t('removeTitle', { name }), body: t(kind === 'plugin' ? 'removePlugin' : 'removeTheme'), action: t('removeAction'), danger: true })) await change({ action: 'delete', kind, slug });
  }

  const columns: Column<Extension>[] = [
    { key: 'name', label: t('name'), value: ({ name }) => name, cell: name },
    { key: 'holes', label: t('holes'), value: ({ holes }) => holes, cell: holes },
    { key: 'version', label: t('version'), value: ({ version }) => version, cell: version, from: 'sm' },
    { key: 'state', label: t('state'), value: ({ active }) => active, cell: state, from: 'sm' },
    ...(mayChange ? [{ key: 'actions', label: t('actions'), cell: actions, quiet: true, from: 'md' as const }] : []),
  ];
</script>

{#snippet name({ name, kind }: Extension)}<span class="block font-medium break-words whitespace-normal">{name}</span><span class="text-xs text-muted">{t(kind)}</span>{/snippet}
{#snippet holes({ holes }: Extension)}{#if holes}{#if allowed('getWordPressHoles')}<a class="badge badge-danger" href="/security#wordpress-holes"><Icon name="triangle-alert" />{t('hole', { count: holes })}</a>{:else}<State state="critical" label={t('hole', { count: holes })} />{/if}{:else}<span class="text-muted">{t('none')}</span>{/if}{/snippet}
{#snippet version({ version, update }: Extension)}<span class="tabular-nums">{version}</span>{#if update}<span class="block text-xs font-medium text-warning">{t('update', { version: update })}</span>{/if}{/snippet}
{#snippet state({ active }: Extension)}<State state={active ? 'active' : 'disabled'} label={t(active ? 'active' : 'inactive')} />{/snippet}
{#snippet actions(extension: Extension)}
  {const { kind, slug, name, active } = $derived(extension)}
  <div class="flex items-center gap-1 md:justify-end">
    {#if kind === 'plugin'}<button type="button" class="btn btn-sm" aria-label={t(active ? 'offOf' : 'onOf', { name })} onclick={() => change({ action: active ? 'deactivate' : 'activate', kind, slug })}>{t(active ? 'off' : 'on')}</button>{/if}
    {#if !active}<button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('remove', { name })} onclick={() => remove(extension)}><Icon name="trash" /></button>{/if}
  </div>
{/snippet}

<Load {query}>
  {#snippet children({ extensions, checked_at })}
    <div class="grid gap-3">
      <div class="flex flex-wrap items-center gap-x-3 gap-y-2">
        <h2 class="text-[15px] font-semibold">{t('title')}</h2>
        <span class="ms-auto"></span>
        {#if checked_at}
          <p class="text-xs text-muted">{t('checked')} <Time at={checked_at} /></p>
          {#if mayChange}<button type="button" class="btn btn-sm" onclick={look}><Icon name="refresh" />{t('look')}</button>{/if}
          {#if allowed('updateWordPress') && extensions.some(({ update }) => update)}<button type="button" class="btn btn-sm btn-primary" onclick={update}>{t('updates')}</button>{/if}
        {/if}
      </div>
      {#if !checked_at}<div class="card"><EmptyState icon="puzzle" title={t('never')} heading="h3">{#if mayChange}<button type="button" class="btn" onclick={look}>{t('look')}</button>{/if}</EmptyState></div>
      {:else}
        <p class="text-[13px] text-muted">{t('about')}</p>
        <Table label={t('title')} rows={sortExtensions(extensions)} {columns} key={({ kind, slug }) => `${kind}:${slug}`} nameOf={({ name }) => name} step={50}>{#snippet empty()}<EmptyState icon="puzzle" title={t('empty')} heading="h3" />{/snippet}</Table>
        {#if extensions.some(({ holes }) => holes)}<p class="text-xs text-muted">{t('data')} <a class="link" href="https://www.wordfence.com/threat-intel/" target="_blank" rel="noopener noreferrer">{t('defiant')}<span class="sr-only">{` ${t('newTab')}`}</span></a>, {t('cve')} <a class="link" href="https://www.cve.org/" target="_blank" rel="noopener noreferrer">{t('mitre')}<span class="sr-only">{` ${t('newTab')}`}</span></a>.</p>{/if}
      {/if}
    </div>
  {/snippet}
</Load>
