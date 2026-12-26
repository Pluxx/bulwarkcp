<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { bytes, number } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';

  type Row = Schemas['Quota']['sites'][number];
  const t = messages('system.quota', {
    active: 'The file system enforces the limits', activeText: 'A site that has reached its limit can’t write any more files. The limit comes from the storage of its customer; a site without a customer has none.', inactive: 'The file system does not enforce the limits', inactiveText: 'The panel still counts the storage every hour and stops new uploads and sites of a customer who is over the limit.',
    problem_filesystem: 'The file system of this server can’t limit users. This needs ext4 or XFS.', problem_kernel: 'The running kernel has no support for limits. On a virtual server the standard kernel of your Linux distribution usually has it; install that and restart the server.',
    problem_package: 'The package “quota” is missing. Switch the feature off and on again to install it.', problem_restart: 'The limits start with the next restart of the server.',
    label: 'Storage of the sites', site: 'Site', used: 'Used', limit: 'Limit', share: 'Share', none: 'None', percent: '{percent} %', empty: 'No sites yet',
  });
  const query = createQuery(() => ({ queryKey: keys.quota, queryFn: () => ok(api.GET('/system/quota')) }));
  const share = ({ used, limit }: Row) => (limit ? (used / limit) * 100 : 0);
  const columns: Column<Row>[] = [
    { key: 'site', label: t('site'), value: (row) => row.site },
    { key: 'used', label: t('used'), value: (row) => row.used, cell: used, num: true },
    { key: 'limit', label: t('limit'), value: (row) => row.limit, cell: limit, num: true },
    { key: 'share', label: t('share'), value: share, cell: meter, from: 'sm' },
  ];
</script>

{#snippet used(row: Row)}{bytes(row.used)}{/snippet}
{#snippet limit(row: Row)}{row.limit ? bytes(row.limit) : t('none')}{/snippet}
{#snippet meter(row: Row)}{#if row.limit}<span class="flex items-center gap-2"><progress class="meter mt-0 max-w-40 {share(row) >= 90 ? 'is-high' : ''}" max={100} value={Math.min(100, share(row))} aria-label="{row.site}: {t('share')}"></progress><span class="tabular-nums">{t('percent', { percent: number(share(row)) })}</span></span>{:else}–{/if}{/snippet}

<Load {query} rows={5}>
  {#snippet children(quota)}
    <section class="card px-4 py-3" aria-labelledby="quota-state">
      <div class="flex flex-wrap items-center gap-2"><h2 id="quota-state" class="text-[15px] font-semibold">{quota.active ? t('active') : t('inactive')}</h2><State state={quota.active ? 'enabled' : 'disabled'} /></div>
      <p class="max-w-prose text-[13px] text-muted">{quota.active ? t('activeText') : t('inactiveText')}</p>
    </section>
    {#if quota.problem}<Notice type="warning">{t(`problem_${quota.problem}`)}</Notice>{/if}
    <Table label={t('label')} rows={quota.sites} {columns} key={(row) => row.site} sort={{ key: 'used', down: true }}>
      {#snippet empty()}<EmptyState icon="globe" title={t('empty')} />{/snippet}
    </Table>
  {/snippet}
</Load>
