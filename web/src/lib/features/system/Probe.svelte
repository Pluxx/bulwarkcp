<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { clock, dateTime, metric, period } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import ChartGrid from '#lib/features/monitoring/ChartGrid.svelte';
  import MetricChart from '#lib/features/monitoring/MetricChart.svelte';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import { chartOf, columnsOf, findings, VALUES, type Findings, type Result, type Value } from './probe.ts';

  const t = messages('system.probe', {
    title: 'Measure for some days', about: 'Small tests that repeat show at what times the disk or the network of this server is slow, and whether the host or your own sites are the reason. Each takes less than a minute.',
    every: 'Repeat every', days: 'For', disk: 'Disk', diskHelp: 'Writes and reads up to 64 MB each time and removes it again.',
    network: 'Network', networkHelp: 'Connects to the public DNS servers of Cloudflare, Google and Quad9 and downloads 10 MB from Cloudflare each time. They see the address of this server.',
    start: 'Start', replaceTitle: 'Start a new series?', replaceBody: 'The results of the last one are deleted.', replace: 'Start and delete',
    running: 'Measuring until {end}, interval: {pause}.', next: 'Next time: {time}.', soon: 'The next result comes within two minutes.', stop: 'Stop', stopTitle: 'Stop measuring?', stopBody: 'The results so far stay here.', over: 'The series ended on {end}.',
    none: 'No results yet', results: 'Results', value: 'Value', usual: 'Usual', worst: 'Worst', worstAt: 'Worst at', hour: 'Slow time of day', hours: '{from} to {to}', noHour: 'None',
    access: 'Response time of the disk', accessHelp: 'How long a single small access takes. This decides how fast databases are. One access in twenty takes longer than the slow ones.', speed: 'Speed of the disk', speedHelp: 'For large files.',
    read: 'Read', write: 'Write', slowRead: 'Slow read', slowWrite: 'Slow write', readAccess: 'Disk: read access', writeAccess: 'Disk: write access', readSpeed: 'Disk: read speed', writeSpeed: 'Disk: write speed',
    latency: 'Response time of the network', latencyHelp: 'Until the nearest server accepts a connection.', download: 'Download', downloadHelp: 'Speed of a download of 10 MB. A gap means that it failed.', lost: 'Lost connections', lostHelp: 'Attempts whose first packet got lost.',
    load: 'Processor meanwhile', loadHelp: 'If the host took much, it is overbooked. If this server was busy itself, look at your sites.', steal: 'Taken by the host', busy: 'Used by this server',
    space: 'Measurements of the disk left out because less than 1 GB is free: {count}.', failed: 'Measurements of the disk that failed: {count}. Its file system may not support them.',
  });
  const query = createQuery(() => ({ queryKey: keys.system.probe, queryFn: () => ok(api.GET('/system/probe')), refetchInterval: ({ state }: { state: { data?: Schemas['Probe'] | undefined } }) => (state.data?.plan?.next_at ? 60_000 : false) }));
  const refresh = () => queryClient.invalidateQueries({ queryKey: keys.system.probe });

  const input = $state({ every_hours: 1, days: 7, disk: true, network: true });
  const form = new Form(async () => {
    if (query.data?.results.length && !(await confirmAction({ title: t('replaceTitle'), body: t('replaceBody'), action: t('replace'), danger: true }))) return;
    await ok(api.PUT('/system/probe', { body: $state.snapshot(input) }));
    await refresh();
  }, []);
  async function stop() {
    if (await confirmAction({ title: t('stopTitle'), body: t('stopBody'), action: t('stop') })) await attempt(async () => { await ok(api.DELETE('/system/probe')); await refresh(); });
  }

  type Row = Findings & { label: string; unit: Value['unit'] };
  const ROWS: [string, Value][] = [
    [t('readAccess'), VALUES.read], [t('writeAccess'), VALUES.write], [t('readSpeed'), VALUES.readSpeed], [t('writeSpeed'), VALUES.writeSpeed],
    [t('latency'), VALUES.latency], [t('lost'), VALUES.lost], [t('download'), VALUES.download], [t('steal'), VALUES.steal],
  ];
  const rows = (results: Result[]): Row[] => ROWS.flatMap(([label, value]) => {
    const found = findings(results, value);
    return found ? [{ label, unit: value.unit, ...found }] : [];
  });
  const columns: Column<Row>[] = [
    { key: 'label', label: t('value'), cell: name },
    { key: 'usual', label: t('usual'), cell: usual, num: true },
    { key: 'worst', label: t('worst'), cell: worst, num: true },
    { key: 'worstAt', label: t('worstAt'), cell: worstAt, from: 'md' },
    { key: 'hour', label: t('hour'), cell: hour, from: 'sm' },
  ];
  const charts = (results: Result[]) => [
    ...(results.some(({ disk }) => disk) ? [
      chartOf('access', t('access'), t('accessHelp'), [{ value: VALUES.read, label: t('read') }, { value: VALUES.write, label: t('write') }, { value: VALUES.slowRead, label: t('slowRead') }, { value: VALUES.slowWrite, label: t('slowWrite') }]),
      chartOf('speed', t('speed'), t('speedHelp'), [{ value: VALUES.readSpeed, label: t('read') }, { value: VALUES.writeSpeed, label: t('write') }]),
    ] : []),
    ...(results.some(({ network }) => network) ? [
      chartOf('latency', t('latency'), t('latencyHelp'), [{ value: VALUES.latency, label: t('latency') }]),
      chartOf('download', t('download'), t('downloadHelp'), [{ value: VALUES.download, label: t('download') }]),
      chartOf('lost', t('lost'), t('lostHelp'), [{ value: VALUES.lost, label: t('lost') }]),
    ] : []),
    chartOf('load', t('load'), t('loadHelp'), [{ value: VALUES.steal, label: t('steal') }, { value: VALUES.busy, label: t('busy') }]),
  ];
  const day = 86_400;
</script>

{#snippet name(row: Row)}<span class="font-medium">{row.label}</span>{/snippet}
{#snippet usual(row: Row)}{metric(row.usual, row.unit)}{/snippet}
{#snippet worst(row: Row)}{metric(row.worst, row.unit)}{/snippet}
{#snippet worstAt(row: Row)}{dateTime(row.worstAt)}{/snippet}
{#snippet hour(row: Row)}{row.slowHour === undefined ? t('noHour') : t('hours', { from: clock(row.slowHour), to: clock(row.slowHour + 1) })}{/snippet}

<Load {query}>
  {#snippet children({ plan, results })}
    {const active = $derived(Boolean(plan?.next_at))}
    {#if plan && active}
      <Notice type="info">
        <div class="flex flex-wrap items-center gap-x-3 gap-y-2">
          <p class="min-w-0 flex-1 basis-64">{t('running', { pause: period(plan.every_hours * 3600), end: dateTime(plan.ends_at) })} {plan.next_at * 1000 > query.dataUpdatedAt ? t('next', { time: dateTime(plan.next_at) }) : t('soon')}</p>
          {#if allowed('stopProbe')}<button type="button" class="btn btn-sm" onclick={stop}>{t('stop')}</button>{/if}
        </div>
      </Notice>
    {:else if allowed('startProbe')}
      <Section title={t('title')} text={t('about')}>
        <form class="grid max-w-3xl gap-4 p-4" novalidate onsubmit={form.submit}>
          {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
          <div class="grid max-w-md gap-4 sm:grid-cols-2">
            <Select label={t('every')} bind:value={input.every_hours} options={[1, 3, 6, 24].map((value) => ({ value, label: period(value * 3600) }))} />
            <Select label={t('days')} bind:value={input.days} options={[1, 3, 7, 14, 30].map((value) => ({ value, label: period(value * day) }))} />
          </div>
          <Checkbox label={t('disk')} help={t('diskHelp')} bind:checked={input.disk} />
          <Checkbox label={t('network')} help={t('networkHelp')} bind:checked={input.network} />
          <div><SubmitButton label={t('start')} busy={form.busy} disabled={!input.disk && !input.network} /></div>
        </form>
      </Section>
    {/if}
    {#if results.length}
      {const [space, failed] = $derived((['space', 'failed'] as const).map((problem) => results.filter(({ disk_problem }) => disk_problem === problem).length))}
      {const data = $derived(columnsOf(results))}
      <div>
        <h2 class="text-[15px] font-semibold">{t('results')}</h2>
        {#if plan && !active}<p class="text-[13px] text-muted">{t('over', { end: dateTime(plan.ends_at) })}</p>{/if}
      </div>
      {#if space}<Notice type="warning">{t('space', { count: space })}</Notice>{/if}
      {#if failed}<Notice type="warning">{t('failed', { count: failed })}</Notice>{/if}
      <Table label={t('results')} rows={rows(results)} {columns} key={(row) => row.label} />
      <ChartGrid charts={charts(results)} columns={3}>{#snippet chart(spec)}<MetricChart {spec} {data} sync="probe" />{/snippet}</ChartGrid>
    {:else if !active}<div class="card"><EmptyState icon="gauge" title={t('none')} /></div>{/if}
  {/snippet}
</Load>
