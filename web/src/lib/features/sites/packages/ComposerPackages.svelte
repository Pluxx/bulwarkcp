<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { run } from '../actions.ts';
  import { packageRows, type PackageRow } from './packages.ts';

  const t = messages('sites.composer', {
    title: 'Composer packages', look: 'Look now', checked: 'Last look:', install: 'Install updates', git: 'This site comes from a Git repository: update the packages there and deploy. A change made here would be lost with the next deploy.',
    name: 'Package', current: 'Installed', update: 'Can be updated to', latest: 'Newest version', holes: 'Known holes', noUpdate: 'None allowed', noNewer: 'No newer version', newTab: '(opens in a new tab)',
    never: 'The panel has not looked at the packages yet', missing: 'No Composer project found', missingText: 'The panel looks for a composer.lock in the files of the site.', fine: 'All packages are up to date',
  });
  /** `quiet`: nothing is said when there is no Composer project. */
  let { siteId, quiet }: { siteId: number; quiet: boolean } = $props();
  const params = $derived({ params: { path: { site_id: siteId } } });
  const query = createQuery(() => ({ queryKey: keys.sites.sub(siteId, 'composer'), queryFn: () => ok(api.GET('/sites/{site_id}/composer', params)) }));
  // The list works without them.
  const holes = createQuery(() => ({ queryKey: keys.holes, queryFn: () => ok(api.GET('/security/holes')), enabled: allowed('getKnownHoles') }));
  const own = $derived(holes.data?.enabled ? (holes.data.sites.find(({ site_id }) => site_id === siteId)?.holes ?? []) : []);
  let updating = $state(false);
  const look = () => run(ok(api.POST('/sites/{site_id}/composer', { ...params, body: { install: false } })));

  const columns: Column<PackageRow>[] = [
    { key: 'name', label: t('name'), value: ({ name }) => name, cell: name },
    { key: 'current', label: t('current'), value: ({ current }) => current, from: 'sm' },
    { key: 'update', label: t('update'), value: ({ update }) => update, cell: update },
    { key: 'latest', label: t('latest'), value: ({ latest }) => latest, from: 'md' },
  ];
</script>

{#snippet name(row: PackageRow)}
  <span class="font-mono [overflow-wrap:anywhere]">{row.name}</span>
  {#if row.holes.length}
    <ul class="mt-1 grid gap-1 whitespace-normal" aria-label={t('holes')}>
      {#each row.holes as hole (hole.title)}<li class="flex items-start gap-1.5 text-xs"><Icon name="triangle-alert" class="mt-0.5 text-warning" /><span class="min-w-0 [overflow-wrap:anywhere]">{#if hole.link}<a class="link" href={hole.link} target="_blank" rel="noopener noreferrer">{hole.title} <span class="sr-only">{t('newTab')}</span></a>{:else}{hole.title}{/if}</span></li>{/each}
    </ul>
  {/if}
{/snippet}
{#snippet update(row: PackageRow)}{#if row.update}<span class="font-medium">{row.update}</span>{:else}<span class="text-xs text-muted">{t(row.latest ? 'noUpdate' : 'noNewer')}</span>{/if}{/snippet}

{#if !quiet || query.data?.found}
  <Load {query}>
    {#snippet children({ found, git, packages, checked_at })}
      {const rows = $derived(packageRows(packages, own))}
      <div class="grid gap-3">
        <div class="flex flex-wrap items-center gap-x-3 gap-y-2">
          <h2 class="text-[15px] font-semibold">{t('title')}</h2>
          <span class="ms-auto"></span>
          {#if checked_at}<p class="text-xs text-muted">{t('checked')} <Time at={checked_at} /></p>{/if}
          {#if checked_at && allowed('updateComposer')}
            <button type="button" class="btn btn-sm" onclick={look}><Icon name="refresh" />{t('look')}</button>
            {#if found && !git && rows.some(({ update }) => update)}<button type="button" class="btn btn-sm btn-primary" onclick={() => (updating = true)}>{t('install')}</button>{/if}
          {/if}
        </div>
        {#if found && git}<Notice>{t('git')}</Notice>{/if}
        {#if !checked_at}
          <div class="card"><EmptyState icon="package" title={t('never')} heading="h3">{#if allowed('updateComposer')}<button type="button" class="btn" onclick={look}>{t('look')}</button>{/if}</EmptyState></div>
        {:else if !found}<div class="card"><EmptyState icon="package" title={t('missing')} text={t('missingText')} heading="h3" /></div>
        {:else}
          <Table label={t('title')} {rows} {columns} key={(row) => row.name} step={50}>{#snippet empty()}<EmptyState icon="circle-check" title={t('fine')} heading="h3" />{/snippet}</Table>
        {/if}
      </div>
    {/snippet}
  </Load>
{/if}
{#if updating}{#await import('./ComposerDialog.svelte') then { default: ComposerDialog }}<ComposerDialog {siteId} onclose={() => (updating = false)} />{/await}{/if}
