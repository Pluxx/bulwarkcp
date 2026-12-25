<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Load from '#lib/ui/Load.svelte';
  import Section from '#lib/ui/Section.svelte';
  import BlockDialog from './BlockDialog.svelte';
  import { countryName } from './countries.ts';

  const t = messages('firewall.blocks', {
    title: 'Blocked countries and networks', edit: 'Change', none: 'No country or network is blocked.', countries: 'Countries', networks: 'Networks', allow: 'Exceptions', scope: 'Applies to',
    all: 'Everything, websites too', noWeb: 'Everything except websites and this panel', ranges: 'One address range|{count} address ranges', loaded: 'Loaded as',
  });
  const query = createQuery(() => ({ queryKey: keys.blocks, queryFn: () => ok(api.GET('/firewall/blocks')) }));
  let editing = $state.raw<Schemas['Blocks']>();
  const rowsOf = (blocks: Schemas['Blocks']) =>
    ([
      [t('countries'), blocks.countries.map(countryName).join(', ')],
      [t('networks'), blocks.networks.join(', ')],
      [t('allow'), blocks.allow.join(', ')],
      [t('scope'), blocks.web ? t('all') : t('noWeb')],
      [t('loaded'), t('ranges', { count: blocks.ranges })],
    ] as const).filter(([, text]) => text);
</script>

<Section title={t('title')}>
  {#snippet actions()}
    {#if query.data && allowed('setBlocks')}<button type="button" class="btn btn-sm" aria-label="{t('edit')}: {t('title')}" onclick={() => (editing = query.data)}>{t('edit')}</button>{/if}
  {/snippet}
  <div class="px-4 py-3 text-[13px]">
    <Load {query} rows={2}>
      {#snippet children(blocks)}
        {#if blocks.countries.length || blocks.networks.length}
          <dl class="grid gap-x-6 gap-y-1 sm:grid-cols-[max-content_1fr]">
            {#each rowsOf(blocks) as [name, text] (name)}<dt class="text-muted">{name}</dt><dd class="min-w-0 break-words">{text}</dd>{/each}
          </dl>
        {:else}<p class="text-muted">{t('none')}</p>{/if}
      {/snippet}
    </Load>
  </div>
</Section>
{#if editing}<BlockDialog blocks={editing} onclose={() => (editing = undefined)} />{/if}
