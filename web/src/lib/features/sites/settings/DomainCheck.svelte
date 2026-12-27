<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import State from '#lib/ui/State.svelte';
  import { domainRows } from './domains.ts';

  const t = messages('sites.domainCheck', { title: 'Domain check', text: 'Address, certificate and mail records of the saved domains, asked when you press the button', check: 'Check domains', again: 'Check again', missing: 'Missing', none: 'This site has no domain that can be checked.' });
  let { id }: { id: number } = $props();
  /** Only the button asks: every look is a dozen DNS requests per domain. */
  const query = createQuery(() => ({ queryKey: keys.siteLooks(id, 'domains'), queryFn: ({ signal }) => ok(api.GET('/sites/{site_id}/domain-check', { params: { path: { site_id: id } }, signal })), enabled: false, retry: false }));
</script>

<Section title={t('title')} text={t('text')}>
  {#snippet actions()}<button type="button" class="btn btn-sm" aria-busy={query.isFetching} onclick={() => query.refetch({ cancelRefetch: false })}><Icon name={query.isFetching ? 'loader' : 'search'} class={query.isFetching ? 'spin' : ''} />{t(query.data ? 'again' : 'check')}</button>{/snippet}
  {#if query.isError && !query.isFetching}<ErrorState error={query.error} retry={() => query.refetch()} />
  {:else if query.data}
    {#if !query.data.length}<p class="p-4 text-[13px] text-muted">{t('none')}</p>{/if}
    {#each query.data as report (report.domain)}
      <div class="border-t border-border px-4 py-3">
        <h3 class="text-[13px] font-semibold break-all">{report.domain}</h3>
        <dl class="mt-1 text-[13px]">
          {#each domainRows(report) as { key, label, state, found, hint } (key)}
            <div class="grid grid-cols-[6rem_1fr] items-start gap-x-3 gap-y-0.5 py-1.5 sm:grid-cols-[6rem_7rem_1fr]">
              <dt class="py-0.5 text-muted">{label}</dt>
              <dd><State state={state === 'missing' ? 'none' : state} label={state === 'missing' ? t('missing') : undefined} /></dd>
              <dd class="min-w-0 py-0.5 max-sm:col-span-2">{#if found}<span class="block font-mono text-xs break-all">{found}</span>{/if}{#if hint}<span class="block">{hint}</span>{/if}</dd>
            </div>
          {/each}
        </dl>
      </div>
    {/each}
  {:else if query.isFetching}<Skeleton rows={4} />{/if}
</Section>
