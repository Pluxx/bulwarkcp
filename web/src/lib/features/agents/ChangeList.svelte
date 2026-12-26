<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { messages } from '#lib/i18n/index.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Load from '#lib/ui/Load.svelte';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';
  import ChangeById from './ChangeById.svelte';
  import ChangeCard from './ChangeCard.svelte';
  import { changesOptions, tierName, type ChangeSet } from './queries.ts';

  const t = messages('changes', {
    waiting: 'Waiting for you', none: 'Nothing to decide', noneText: 'When the assistant or an agent wants to change something, it waits here for 15 minutes.',
    past: 'Decided', filter: 'Filter changes', what: 'Change', who: 'Proposed by', assistant: 'Assistant', tier: 'Kind', state: 'State', when: 'When', noPast: 'No decided changes yet', details: 'Proposed change', close: 'Close',
  });
  const pending = createQuery(() => changesOptions('pending'));
  const all = createQuery(() => changesOptions());
  /** The address names the open one, so that it can be linked to. */
  const opened = $derived(Number(page.url.searchParams.get('change')) || undefined);
  const close = () => void goto('/agents', { replace: true, reset: false });
  const columns: Column<ChangeSet>[] = [
    { key: 'what', label: t('what'), value: (c) => c.summary, cell: what },
    { key: 'who', label: t('who'), value: (c) => c.agent ?? t('assistant'), from: 'md' },
    { key: 'tier', label: t('tier'), value: (c) => tierName(c.tier), from: 'lg' },
    { key: 'state', label: t('state'), value: (c) => c.state, cell: state },
    { key: 'when', label: t('when'), value: (c) => c.created_at, cell: when, from: 'sm' },
  ];
</script>

{#snippet what(change: ChangeSet)}<a class="link font-medium break-words" href="/agents?change={change.id}" data-sveltekit-reset="false">{change.summary}</a>{/snippet}
{#snippet state(change: ChangeSet)}<State state={change.state} />{/snippet}
{#snippet when(change: ChangeSet)}<Time at={change.created_at} />{/snippet}

<section class="grid max-w-4xl gap-3">
  <h2 class="text-[15px] font-semibold">{t('waiting')}</h2>
  <Load query={pending} rows={4}>
    {#snippet children(changes)}
      {#each changes as change (change.id)}<ChangeCard {change} />{:else}<div class="card"><EmptyState icon="circle-check" heading="h3" title={t('none')} text={t('noneText')} /></div>{/each}
    {/snippet}
  </Load>
</section>
<section>
  <h2 class="mb-2 text-[15px] font-semibold">{t('past')}</h2>
  <Load query={all}>
    {#snippet children(changes)}
      {const decided = $derived(changes.filter((c) => c.state !== 'pending'))}
      <Table folds={false} label={t('past')} rows={decided} {columns} key={(c) => c.id} filter={decided.length > 5 ? t('filter') : undefined} sort={{ key: 'when', down: true }}>
        {#snippet empty()}<EmptyState icon="history" heading="h3" title={t('noPast')} />{/snippet}
      </Table>
    {/snippet}
  </Load>
</section>
{#if opened}
  <Dialog title={t('details')} size="lg" onclose={close}>
    <ChangeById id={opened} />
    {#snippet footer()}<button type="button" class="btn" onclick={close}>{t('close')}</button>{/snippet}
  </Dialog>
{/if}
