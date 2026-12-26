<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { metric, number, period } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import State from '#lib/ui/State.svelte';
  import Time from '#lib/ui/Time.svelte';

  type Disk = Schemas['DiskHealth'];
  const t = messages('monitoring.disks', {
    text: 'What the disks report about themselves. Have a backup ready, because a disk can also fail without a warning.', refresh: 'Refresh',
    none: 'No disk reports its health', noneText: 'This is normal for virtual servers: their provider looks after the disks.',
    ok: 'Healthy', warning: 'Needs attention', failing: 'About to fail', unknown: 'Unknown', checked: 'Checked', running: 'Running for', temperature: 'Temperature', wear: 'Wear', worn: '{percent} % used up', sectors: 'Bad sectors',
    asleep: 'The disk is asleep, and the panel does not wake it up. Its health is read when it is in use.',
    test: 'Self-test', test_running: 'Running', test_passed: 'Passed', test_failed: 'Failed', start: 'Start self-test', startOf: 'Start self-test of {name}', started: 'The self-test runs. The result is here in about three minutes. The server keeps working.', replace: 'Back up this server now and have the disk replaced.',
    reason_failed: 'The disk itself reports that it is failing.', reason_reallocated: 'The disk has replaced damaged sectors. If the number grows, replace the disk.', reason_pending: 'Some sectors can’t be read reliably.', reason_wear: 'The disk is close to the end of its expected life.', reason_spare: 'The disk has hardly any spare memory left to replace damaged cells.',
    reason_media_errors: 'The disk could not read or write some data correctly.', reason_temperature: 'The disk is too hot. Check the cooling.', reason_test_failed: 'The last self-test found an error.', reason_unsupported: 'This disk does not report its health, for example because it is virtual or behind a RAID controller.',
    reason_no_answer: 'The disk did not answer. The values below are from the last check that worked.', reason_gone: 'The disk has disappeared. If nobody removed it, it may have failed.',
  });
  const query = createQuery(() => ({ queryKey: keys.diskHealth, queryFn: () => ok(api.GET('/system/disk-health')) }));
  const RANK: Disk['state'][] = ['failing', 'warning', 'ok', 'unknown'];
  const sorted = (disks: Disk[]) => disks.toSorted((a, b) => RANK.indexOf(a.state) - RANK.indexOf(b.state));
  const STATES: Record<Disk['state'], string> = { ok: 'ok', warning: 'warning', failing: 'critical', unknown: 'unknown' };

  const test = (name: string) => attempt(async () => {
    await ok(api.POST('/system/disk-health', { body: { name } }));
    toast(t('started'), { type: 'success' });
    await queryClient.invalidateQueries({ queryKey: keys.diskHealth });
  });
</script>

{#snippet fact(label: string, value: string)}<div class="min-w-0"><dt class="text-xs text-muted">{label}</dt><dd class="text-[13px] tabular-nums">{value}</dd></div>{/snippet}

<div class="flex flex-wrap items-center gap-2">
  <p class="min-w-0 flex-1 basis-60 text-[13px] text-muted">{t('text')}</p>
  <button type="button" class="btn btn-sm" aria-busy={query.isFetching} onclick={() => query.refetch()}><Icon name={query.isFetching ? 'loader' : 'refresh'} class={query.isFetching ? 'spin' : ''} />{t('refresh')}</button>
</div>
<Load {query} rows={6}>
  {#snippet children(disks)}
    {#if disks.length === 0}<div class="card"><EmptyState icon="hard-drive" title={t('none')} text={t('noneText')} /></div>{/if}
    {#each sorted(disks) as disk (disk.name)}
      <section class="card" aria-labelledby="disk-{disk.name}">
        <header class="flex flex-wrap items-center gap-x-3 gap-y-2 px-4 pt-3.5 pb-2">
          <div class="min-w-0 flex-1 basis-40"><h2 id="disk-{disk.name}" class="text-[15px] font-semibold break-words">{disk.model || disk.name}</h2><p class="text-xs text-muted">{#if disk.model}<span class="font-mono">{disk.name}</span>{' · '}{/if}{t('checked')} <Time at={disk.checked_at} /></p></div>
          <State state={STATES[disk.state]} label={t(disk.state)} />
        </header>
        {#if disk.reasons.length}
          <ul class="grid gap-1 px-4 pb-2 text-[13px]">{#each disk.reasons as reason (reason)}<li>{t(`reason_${reason}`)}</li>{/each}</ul>
        {/if}
        {#if disk.state === 'unknown' && !disk.reasons.length}<p class="px-4 pb-2 text-[13px]">{t('asleep')}</p>{/if}
        {#if disk.state === 'failing'}<p class="px-4 pb-2 text-[13px] font-semibold">{t('replace')}</p>{/if}
        {#if !disk.reasons.includes('unsupported')}
          <div class="flex flex-wrap items-end gap-x-4 gap-y-3 border-t border-border px-4 py-3">
            <dl class="grid min-w-0 flex-1 basis-60 grid-cols-[repeat(auto-fit,minmax(8rem,1fr))] gap-x-4 gap-y-2">
              {#if disk.hours}{@render fact(t('running'), period(disk.hours >= 48 ? Math.round(disk.hours / 24) * 86_400 : disk.hours * 3600))}{/if}
              {#if disk.wear_percent !== undefined}{@render fact(t('wear'), t('worn', { percent: disk.wear_percent }))}{/if}
              {#if disk.bad_sectors !== undefined}{@render fact(t('sectors'), number(disk.bad_sectors))}{/if}
              {#if disk.temperature}{@render fact(t('temperature'), metric(disk.temperature, 'celsius'))}{/if}
              {#if disk.test}{@render fact(t('test'), t(`test_${disk.test}`))}{/if}
            </dl>
            {#if allowed('testDisk') && !disk.reasons.includes('gone')}<button type="button" class="btn btn-sm" aria-label={t('startOf', { name: disk.name })} disabled={disk.test === 'running'} onclick={() => test(disk.name)}>{t('start')}</button>{/if}
          </div>
        {/if}
      </section>
    {/each}
  {/snippet}
</Load>
