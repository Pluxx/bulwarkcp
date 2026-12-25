<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import type { Snippet } from 'svelte';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import Popover from '#lib/ui/Popover.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import { refreshAfterJobs } from '../actions.ts';
  import CreateSite from '../CreateSite.svelte';
  import { sitesOptions } from '../queries.ts';
  import { firstSite, lastSite, rememberSite } from './last.ts';
  import SiteList from './SiteList.svelte';

  const t = messages('sites.central', { site: 'Site: {site}', choose: 'Choose a site', page: 'Site overview', none: 'No sites yet', noneText: 'Files and terminals belong to a site.', gone: 'This site does not exist', goneText: 'It was deleted, or you have no access to it. Choose another one above.' });
  type Props = {
    title: string;
    /** First part of the address; the site follows it. */
    section: 'files' | 'terminal';
    /** One line below the title. */
    note?: string;
    /** Gets the site from the address at once, and what the list knows about it when that is there. */
    children: Snippet<[number, Schemas['SiteSummary'] | undefined]>;
  };
  /** A page in the main menu for a part of one site: the site is chosen at the top and stands in the address. */
  let { title, section, note, children }: Props = $props();
  const query = createQuery(() => sitesOptions());
  const asked = $derived(page.params.id);
  const id = $derived(asked && /^\d+$/.test(asked) ? Number(asked) : 0);
  const site = $derived(query.data?.find((one) => one.id === id));
  const missing = $derived(asked !== undefined && (!id || (query.data !== undefined && !site)));

  $effect(() => {
    if (asked !== undefined) return;
    const first = firstSite(query.data ?? [], lastSite());
    if (first) void goto(`/${section}/${first.id}`, { replace: true, reset: false });
  });
  $effect(() => {
    if (site) rememberSite(site.id);
  });
  $effect(() => (id ? refreshAfterJobs(id) : undefined));
</script>

<PageHeader {title}>
  {#snippet extra()}
    {#if query.data?.length}
      <Popover class="btn btn-sm max-w-full min-w-0" align="start" label={site ? t('site', { site: site.domain }) : t('choose')}>
        {#snippet trigger()}<Icon name="globe" /><span class="truncate">{site?.domain ?? t('choose')}</span><Icon name="chevron-down" />{/snippet}
        {#snippet children(close)}<SiteList sites={query.data!} current={id} onchoose={(next) => { close(); if (next !== id) void goto(`/${section}/${next}`, { reset: false }); }} />{/snippet}
      </Popover>
    {/if}
  {/snippet}
  {#snippet actions()}{#if site}<a class="link text-[13px]" href="/sites/{site.id}">{t('page')}</a>{/if}{/snippet}
</PageHeader>
<Page>
  {#if note}<p class="-mt-4 text-[13px] text-muted">{note}</p>{/if}
  {#if missing}<div class="card"><EmptyState icon="globe" title={t('gone')} text={t('goneText')} /></div>
  {:else if query.data?.length === 0}<div class="card"><EmptyState icon="globe" title={t('none')} text={t('noneText')}><CreateSite /></EmptyState></div>
  {:else if query.isError && !query.data}<div class="card"><ErrorState error={query.error} retry={() => query.refetch()} /></div>
  {:else if id}{#key id}{@render children(id, site)}{/key}
  {:else}<div class="card"><Skeleton rows={8} /></div>{/if}
</Page>
