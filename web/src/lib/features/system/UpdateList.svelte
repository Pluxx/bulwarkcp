<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import { packagesOptions } from './queries.ts';

  type Package = Schemas['Package'];
  const t = messages('system.updates', {
    label: 'Waiting updates', filter: 'Filter packages', name: 'Package', current: 'Installed', candidate: 'New', kind: 'Kind', security: 'Security', normal: 'Normal',
    summary: '{security} for security, {total} in total', installSecurity: 'Install security updates', installAll: 'Install all updates', title: 'Install all {count} updates?', body: 'Services such as nginx or the database restart if they are updated, which interrupts sites for some seconds.', action: 'Install updates',
    none: 'Everything is up to date', noneText: 'New updates show up here once a day.', auto: 'Automatic security updates',
  });
  /** With `onstart` the caller shows the log of the job, otherwise the drawer does. */
  let { onstart }: { onstart?: (job: number) => void } = $props();
  const query = createQuery(packagesOptions);

  async function upgrade(security_only: boolean, count: number) {
    if (!security_only && !(await confirmAction({ title: t('title', { count }), body: t('body'), action: t('action') }))) return;
    await attempt(async () => {
      const job = await startJob(ok(api.POST('/system/packages/upgrade', { body: { security_only } })), { log: onstart ? 'here' : true });
      onstart?.(job);
    });
  }
  const columns: Column<Package>[] = [
    { key: 'name', label: t('name'), value: (p) => p.name, cell: name },
    { key: 'kind', label: t('kind'), value: (p) => (p.security ? t('security') : t('normal')), cell: kind },
    { key: 'current', label: t('current'), value: (p) => p.current, cell: current, from: 'md' },
    { key: 'candidate', label: t('candidate'), value: (p) => p.candidate, cell: candidate, from: 'sm' },
  ];
</script>

{#snippet name(item: Package)}<span class="font-medium break-all">{item.name}</span>{/snippet}
{#snippet kind(item: Package)}{#if item.security}<span class="badge badge-warning">{t('security')}</span>{:else}<span class="text-muted">{t('normal')}</span>{/if}{/snippet}
{#snippet current(item: Package)}<span class="font-mono text-xs">{item.current}</span>{/snippet}
{#snippet candidate(item: Package)}<span class="font-mono text-xs">{item.candidate}</span>{/snippet}

<Load {query}>
  {#snippet children(packages)}
    {const urgent = $derived(packages.filter((p) => p.security))}
    {#if packages.length}
      <div class="flex flex-wrap items-center gap-2">
        <p class="me-auto text-[13px]">{t('summary', { security: urgent.length, total: packages.length })}</p>
        {#if allowed('upgradePackages')}
          <button type="button" class="btn btn-sm {urgent.length ? '' : 'btn-primary'}" onclick={() => upgrade(false, packages.length)}>{t('installAll')}</button>
          {#if urgent.length}<button type="button" class="btn btn-sm btn-primary" onclick={() => upgrade(true, urgent.length)}>{t('installSecurity')}</button>{/if}
        {/if}
      </div>
    {/if}
    <Table label={t('label')} rows={[...urgent, ...packages.filter((p) => !p.security)]} {columns} key={(p) => p.name} filter={packages.length ? t('filter') : undefined}>
      {#snippet empty()}
        <EmptyState icon="circle-check" title={t('none')} text={t('noneText')}>{#if allowed('getSettings')}<a class="btn" href="/settings">{t('auto')}</a>{/if}</EmptyState>
      {/snippet}
    </Table>
  {/snippet}
</Load>
