<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { jobsOptions } from '#lib/features/jobs/queries.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { bitRate, byteRate, dateTime, metric, number } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { isOver, jobsPanel, startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';

  type Disk = Schemas['BenchmarkDisk'];
  type Network = Schemas['BenchmarkNetwork'];
  const t = messages('system.benchmark', {
    title: 'Run a benchmark', about: 'Measures this server with YABS. Sites can answer slowly meanwhile.',
    disk: 'Disk', diskHelp: 'Up to 3 minutes. Writes a test file of 2 GB and removes it.',
    network: 'Network', networkHelp: 'About 5 to 15 minutes. Sends and receives at full speed to 8 places in the world, which can use many GB of your traffic.',
    processor: 'Processor', processorHelp: 'About 5 to 15 minutes with Geekbench 6; needs 2 GB of memory. Its result, with the model of the processor, is published on geekbench.com.',
    source: 'The tools for the tests are downloaded from GitHub and geekbench.com. They run without any rights on this server and are removed afterwards.',
    start: 'Start', running: 'The benchmark is running.', queued: 'The benchmark starts when the work before it is done.', log: 'Show log',
    none: 'No results yet', noneText: 'The last 10 results stay here.', result: 'Result',
    diskTable: 'Speed of the disk', block: 'Block size', read: 'Read', write: 'Write', both: 'Together', ops: '{count} IOPS',
    networkTable: 'Speed of the network', place: 'Place', protocol: 'Protocol', send: 'Send', receive: 'Receive', latency: 'Latency', busy: 'Server busy',
    score: 'Geekbench 6', single: 'One core', multi: 'All cores', details: 'Details on geekbench.com', newTab: '(opens in a new tab)',
  });

  const results = createQuery(() => ({ queryKey: keys.system.benchmarks, queryFn: () => ok(api.GET('/system/benchmarks')) }));
  const jobs = createQuery(() => jobsOptions());
  const active = $derived(jobs.data?.find((job) => job.kind === 'system.benchmark' && !isOver(job.state)));

  let input = $state<Schemas['BenchmarkInput']>({ disk: true, network: true, processor: false });
  const form = new Form(async () => {
    await startJob(ok(api.POST('/system/benchmarks', { body: $state.snapshot(input) })));
  }, []);

  let chosen = $state<number>();
  const diskColumns: Column<Disk>[] = [
    { key: 'block', label: t('block'), value: (d) => d.block, sortable: false },
    { key: 'read', label: t('read'), cell: read, num: true },
    { key: 'write', label: t('write'), cell: write, num: true },
    { key: 'both', label: t('both'), cell: both, num: true, from: 'sm' },
  ];
  const networkColumns: Column<Network>[] = [
    { key: 'place', label: t('place'), value: (n) => n.place, cell: place },
    { key: 'protocol', label: t('protocol'), value: (n) => n.protocol, from: 'md' },
    { key: 'send', label: t('send'), value: (n) => n.send, cell: send, num: true },
    { key: 'receive', label: t('receive'), value: (n) => n.receive, cell: receive, num: true },
    { key: 'latency', label: t('latency'), value: (n) => n.latency, cell: latency, num: true, from: 'sm' },
  ];
</script>

{#snippet speed(rate: number, ops: number)}<span class="block font-medium">{byteRate(rate)}</span><span class="block text-xs text-muted">{t('ops', { count: number(ops) })}</span>{/snippet}
{#snippet read(d: Disk)}{@render speed(d.read, d.read_ops)}{/snippet}
{#snippet write(d: Disk)}{@render speed(d.write, d.write_ops)}{/snippet}
{#snippet both(d: Disk)}{@render speed(d.read + d.write, d.read_ops + d.write_ops)}{/snippet}
{#snippet place(n: Network)}<span class="block font-medium">{n.place}</span><span class="block text-xs text-muted">{n.provider}<span class="md:hidden">{` · ${n.protocol}`}</span></span>{/snippet}
{#snippet bits(rate: number)}{#if rate}{bitRate(rate)}{:else}<span class="text-xs text-muted">{t('busy')}</span>{/if}{/snippet}
{#snippet send(n: Network)}{@render bits(n.send)}{/snippet}
{#snippet receive(n: Network)}{@render bits(n.receive)}{/snippet}
{#snippet latency(n: Network)}{n.latency ? metric(n.latency, 'milliseconds') : '–'}{/snippet}

{#if active}
  <Notice type="info">{active.state === 'running' ? t('running') : t('queued')} <button type="button" class="link" onclick={() => jobsPanel.show(active.id)}>{t('log')}</button></Notice>
{:else if allowed('runBenchmark')}
  <Section title={t('title')} text={t('about')}>
    <form class="grid max-w-3xl gap-3 p-4" novalidate onsubmit={form.submit}>
      {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
      <Checkbox label={t('disk')} help={t('diskHelp')} bind:checked={input.disk} />
      <Checkbox label={t('network')} help={t('networkHelp')} bind:checked={input.network} />
      <Checkbox label={t('processor')} help={t('processorHelp')} bind:checked={input.processor} />
      <p class="help">{t('source')}</p>
      <div><SubmitButton label={t('start')} busy={form.busy} disabled={!input.disk && !input.network && !input.processor} /></div>
    </form>
  </Section>
{/if}

<Load query={results}>
  {#snippet children(list)}
    {const one = $derived(list.find(({ at }) => at === chosen) ?? list[0])}
    {#if one}
      <Select label={t('result')} class="[&>select]:max-w-64" value={one.at} onchange={(event) => (chosen = Number(event.currentTarget.value))} options={list.map(({ at }) => ({ value: at, label: dateTime(at) }))} />
      {#if one.processor}
        <Section title={t('score')}>
          {#snippet actions()}<a class="link text-[13px]" href={one.processor!.url} target="_blank" rel="noopener noreferrer">{t('details')} <Icon name="external-link" class="inline size-3.5" /><span class="sr-only">{t('newTab')}</span></a>{/snippet}
          <dl class="flex flex-wrap gap-x-12 gap-y-3 px-4 py-3">
            {#each [[t('single'), one.processor.single], [t('multi'), one.processor.multi]] as const as [label, score] (label)}
              <div><dt class="text-xs text-muted">{label}</dt><dd class="text-[22px] font-semibold tabular-nums">{number(score)}</dd></div>
            {/each}
          </dl>
        </Section>
      {/if}
      {#if one.disk.length}<Table label={t('diskTable')} rows={one.disk} columns={diskColumns} key={(d) => d.block} />{/if}
      {#if one.network.length}<Table label={t('networkTable')} rows={one.network} columns={networkColumns} key={(n) => n.provider + n.place + n.protocol} />{/if}
    {:else}
      <div class="card"><EmptyState icon="gauge" title={t('none')} text={t('noneText')} /></div>
    {/if}
  {/snippet}
</Load>
