<script lang="ts">
  import { SvelteSet } from 'svelte/reactivity';
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import { filterRows } from '#lib/ui/rows.ts';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import { groupName, unitName } from './texts.ts';
  import { GROUPS, type Metric } from './series.ts';

  const t = messages('monitoring.choose', {
    title: 'Choose metrics', search: 'Search metrics', count: '{shown} of {total} recorded', reset: 'Default set', cancel: 'Cancel', save: 'Save selection',
    saved: 'Selection saved', none: 'No metric matches', why: 'Only recorded metrics use memory and disk space. History starts when a metric is switched on.',
  });
  let { catalog, onclose }: { catalog: Metric[]; onclose: () => void } = $props();
  const uid = $props.id();
  let query = $state('');
  // svelte-ignore state_referenced_locally
  const chosen = new SvelteSet(catalog.filter((m) => m.enabled).map((m) => m.id));
  const found = $derived(filterRows(catalog, (m) => [m.title, m.id, m.help, groupName(m.group)], query));
  const groups = $derived(GROUPS.map((group) => ({ group, metrics: found.filter((m) => m.group === group) })).filter((g) => g.metrics.length));

  const form = new Form(async () => {
    await ok(api.PUT('/metrics/catalog', { body: { enabled: catalog.filter((m) => chosen.has(m.id)).map((m) => m.id) } }));
    await queryClient.invalidateQueries({ queryKey: keys.metrics.all });
    toast(t('saved'), { type: 'success' });
    onclose();
  });
  const picked = (metrics: Metric[]) => metrics.filter((m) => chosen.has(m.id)).length;
  function setAll(metrics: Metric[], on: boolean) {
    for (const { id } of metrics) {
      if (on) chosen.add(id);
      else chosen.delete(id);
    }
  }
</script>

<Dialog title={t('title')} size="lg" {onclose} onsubmit={form.submit} busy={form.busy}>
  <p class="mb-3 text-[13px] text-muted">{t('why')}</p>
  {#if form.message}<div class="mb-3"><Notice type="error">{form.message}</Notice></div>{/if}
  <div class="mb-3 flex flex-wrap items-center gap-2">
    <div class="relative min-w-0 flex-1 basis-56">
      <Icon name="search" class="pointer-events-none absolute start-2.5 top-1/2 size-3.5 -translate-y-1/2 text-subtle" />
      <input type="search" class="input ps-8" placeholder={t('search')} aria-label={t('search')} bind:value={query} />
    </div>
    <span class="text-xs text-subtle" role="status">{t('count', { shown: chosen.size, total: catalog.length })}</span>
  </div>
  {#each groups as { group, metrics } (group)}
    {const count = $derived(picked(metrics))}
    <fieldset class="mb-3 rounded-md border border-border">
      <legend class="sr-only">{groupName(group)}</legend>
      <label class="flex min-h-9 items-center gap-2 border-b border-border bg-surface-2 px-3 text-[13px] font-semibold">
        <input type="checkbox" class="checkbox" checked={count === metrics.length} indeterminate={count > 0 && count < metrics.length} onchange={(event) => setAll(metrics, event.currentTarget.checked)} />
        {groupName(group)}<span class="ms-auto text-xs font-normal text-subtle">{count} / {metrics.length}</span>
      </label>
      <ul class="grid px-3 py-1 sm:grid-cols-2 sm:gap-x-6">
        {#each metrics as item (item.id)}
          <li class="py-1">
            <label class="flex min-h-6 items-center gap-2 text-[13px]">
              <input type="checkbox" class="checkbox" aria-describedby="{uid}-{item.id}" checked={chosen.has(item.id)} onchange={(event) => setAll([item], event.currentTarget.checked)} />
              <span class="min-w-0 break-words">{item.title}</span>
            </label>
            <p id="{uid}-{item.id}" class="ps-6 text-xs text-muted">{#if item.help}{item.help}{' '}{/if}<span class="whitespace-nowrap">({unitName(item.unit)})</span></p>
          </li>
        {/each}
      </ul>
    </fieldset>
  {:else}
    <EmptyState icon="search" title={t('none')} />
  {/each}
  {#snippet footer()}
    <button type="button" class="btn btn-ghost me-auto" onclick={() => { setAll(catalog, false); setAll(catalog.filter((m) => m.default), true); }}>{t('reset')}</button>
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('save')} busy={form.busy} />
  {/snippet}
</Dialog>
