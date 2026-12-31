<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { messages } from '#lib/i18n/index.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import CodingTabs from './CodingTabs.svelte';
  import { codingOptions, studioOptions } from './queries.ts';
  import { groupsOf, isLive, keyOf } from './studio.ts';
  import StudioRow from './StudioRow.svelte';

  const t = messages('coding.studio', {
    title: 'Agents', studio: 'Studio', settings: 'Programs and settings', waiting: 'Waits for you', working: 'At work', done: 'Done in the last day',
    none: 'Nothing waits for you', noneText: 'Start an agent in a workspace, or a task on its board. Then you see here who needs you, what is at work and what was done.', open: 'Go to the workspaces',
  });
  const coding = createQuery(() => codingOptions());
  const studio = createQuery(() => ({ ...studioOptions(), refetchInterval: ({ state }) => (isLive(state.data?.items ?? []) ? 15_000 : false) }));
</script>

<PageHeader title={t('title')} note={t('studio')}>
  {#snippet actions()}<a class="btn btn-sm btn-icon" href="/coding/settings" aria-label={t('settings')}><Icon name="settings" /></a>{/snippet}
  {#snippet tabs()}<CodingTabs current="studio" />{/snippet}
</PageHeader>
<Page>
  <Load query={coding}>
    {#snippet children(all)}
      <Load query={studio}>
        {#snippet children(found)}
          {#each groupsOf(found.items) as { group, items } (group)}
            <section class="grid gap-3" aria-labelledby="studio-{group}">
              <h2 id="studio-{group}" class="flex items-baseline gap-2 text-[15px] font-semibold">{t(group)}<span class="text-xs font-normal text-muted tabular-nums">{items.length}</span></h2>
              <ul class="card divide-y divide-border overflow-hidden">
                {#each items as item (keyOf(item))}<StudioRow {item} coding={all} />{/each}
              </ul>
            </section>
          {:else}
            <div class="card"><EmptyState icon="circle-check" title={t('none')} text={t('noneText')}><a class="btn btn-sm" href="/coding">{t('open')}</a></EmptyState></div>
          {/each}
        {/snippet}
      </Load>
    {/snippet}
  </Load>
</Page>
