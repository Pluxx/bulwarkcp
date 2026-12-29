<script lang="ts">
  import type { Schemas } from '#lib/api/types.ts';
  import FavouriteButton from '#lib/features/notes/FavouriteButton.svelte';
  import TagFilter from '#lib/features/notes/TagFilter.svelte';
  import TagList from '#lib/features/notes/TagList.svelte';
  import { allTags } from '#lib/features/notes/notes.ts';
  import { bytes, number } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { feature } from '#lib/session.svelte.ts';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import type { Snippet } from 'svelte';

  type Site = Schemas['SiteSummary'];
  const t = messages('sites.table', {
    label: 'Sites', filter: 'Filter sites', domain: 'Domain', name: 'Site name', kind: 'Kind', state: 'State', tls: 'Certificate', disk: 'Disk', requests: 'Requests, 24 h', errors: 'Errors, 24 h',
    php: 'PHP {version}', static: 'Static', app: 'App', proxy: 'Proxy', container: 'Container app', noTls: 'None', unmeasured: 'Not measured yet',
  });
  /** `largest`: sorted by disk space, which is then also shown on a small screen. */
  let { sites, empty, toolbar, largest = false, chosen = $bindable() }: { sites: Site[]; /** Ids of the chosen sites; bind it to let rows be chosen. */ chosen?: (number | string)[]; empty?: Snippet; toolbar?: Snippet; largest?: boolean } = $props();

  const kind = (site: Site) => (site.container_app ? t('container') : site.kind === 'php' ? t('php', { version: site.php_version ?? '' }) : ['static', 'app', 'proxy'].includes(site.kind) ? t(site.kind as 'static') : site.kind);
  const tags = $derived(allTags(sites));
  let wanted = $state('');
  // A tag that no site has any more filters nothing.
  const tag = $derived(tags.includes(wanted) ? wanted : '');
  const rows = $derived(tag ? sites.filter((site) => site.tags?.includes(tag)) : sites);
  const columns = $derived<Column<Site>[]>([
    { key: 'domain', label: t('domain'), value: (s) => s.domain, cell: domain },
    { key: 'name', label: t('name'), value: (s) => s.name, cell: name, from: 'lg' },
    { key: 'kind', label: t('kind'), value: kind, cell: kindCell, from: 'md' },
    { key: 'state', label: t('state'), value: (s) => s.state, cell: state },
    { key: 'tls', label: t('tls'), value: (s) => s.tls, cell: tls, from: 'sm' },
    { key: 'disk', label: t('disk'), value: (s) => s.disk_bytes, cell: disk, num: true, ...(!largest && { from: 'lg' as const }) },
    ...(feature('traffic')
      ? ([
          { key: 'requests', label: t('requests'), value: (s) => s.requests_24h, cell: requests, num: true, from: 'xl' },
          { key: 'errors', label: t('errors'), value: (s) => s.errors_24h, cell: errors, num: true, from: 'xl' },
        ] satisfies Column<Site>[])
      : []),
  ]);
</script>

{#snippet domain(site: Site)}
  <div class="flex items-center gap-1">
    <FavouriteButton kind="site" id={site.id} name={site.domain} favourite={site.favourite} />
    <div class="min-w-0"><a class="link font-medium break-all" href="/sites/{site.id}">{site.domain}</a><TagList tags={site.tags} /></div>
  </div>
{/snippet}
{#snippet name(site: Site)}<span class="font-mono text-xs">{site.name}</span>{/snippet}
{#snippet kindCell(site: Site)}<span class="whitespace-nowrap">{kind(site)}</span>{/snippet}
{#snippet state(site: Site)}<State state={site.state} />{/snippet}
{#snippet tls(site: Site)}<State state={site.tls} label={site.tls === 'none' ? t('noTls') : undefined} />{/snippet}
{#snippet disk(site: Site)}{#if site.disk_bytes}{bytes(site.disk_bytes)}{:else}<span class="text-xs whitespace-nowrap text-muted">{t('unmeasured')}</span>{/if}{/snippet}
{#snippet requests(site: Site)}{number(site.requests_24h)}{/snippet}
{#snippet errors(site: Site)}{number(site.errors_24h)}{/snippet}

{#snippet tools()}
  {#if tags.length}<TagFilter {tags} bind:value={() => tag, (value) => (wanted = value)} />{/if}
  {@render toolbar?.()}
{/snippet}

<Table label={t('label')} {rows} step={rows.some(({ tags }) => tags?.length) ? 200 : undefined} pinned={(s) => s.favourite === true} {columns} key={(s) => s.id} filter={t('filter')} sort={largest ? { key: 'disk', down: true } : { key: 'domain', down: false }} {empty} toolbar={tags.length || toolbar ? tools : undefined} bind:chosen nameOf={(s) => s.domain} />
