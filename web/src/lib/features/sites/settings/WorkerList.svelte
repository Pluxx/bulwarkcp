<script lang="ts">
  import { tick } from 'svelte';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { MAX_WORKERS, RANGES, workerFrom, type Preset, type WorkerDraft } from './form.ts';

  const t = messages('sites.workers', {
    about: 'They run as the user of the site and start again after each deploy. One that ends is started again, after pauses of up to 2 minutes if it keeps ending. Together they may use at most the memory of the site.', pause: 'They stop during maintenance and while the site is suspended, and copies of the site start without them. Their output is in the logs.', scheduler: 'The TYPO3 scheduler runs every few minutes instead: add it under Cron.',
    name: 'Name', command: 'Command', commandHelp: 'Runs in the site’s files, without a shell.', count: 'How many at once', memory: 'Memory for each (MB)', hours: 'Start anew after (hours)', hoursHelp: '0 means never.', remove: 'Remove {name}', removeEmpty: 'Remove this command',
    own: 'Add command', symfony: 'Symfony Messenger', typo3: 'TYPO3 Messenger', laravel: 'Laravel queue', presets: 'Ready-made:',
  });
  let { workers = $bindable(), php, error }: { workers: WorkerDraft[]; php: boolean; error: (name: string) => string | undefined } = $props();
  let box: HTMLElement;

  async function add(preset: Preset) {
    workers.push(workerFrom(preset, workers));
    await tick();
    box.querySelector<HTMLElement>('li:last-child input')?.focus();
  }
  async function remove(index: number) {
    workers.splice(index, 1);
    await tick();
    box.querySelector<HTMLElement>('[data-add]')?.focus();
  }
</script>

{#snippet amount(worker: WorkerDraft, i: number, field: 'count' | 'memory_mb' | 'max_hours', label: string, help?: string)}
  {const [min, max] = $derived(RANGES[`workers.${field}`])}
  <TextField {label} {help} type="number" step="1" {min} {max} inputmode="numeric" bind:value={() => worker[field] ?? 0, (value) => (worker[field] = value as number)} error={error(`workers.${i}.${field}`)} />
{/snippet}

<div class="p-4" bind:this={box}>
  <p class="mb-3 text-[13px] text-muted">{t('about')} {t('pause')} {#if php}{t('scheduler')}{/if}</p>
  <ul class="grid gap-3">
    {#each workers as worker, i (worker)}
      {const name = $derived(worker.name ? t('remove', { name: worker.name }) : t('removeEmpty'))}
      <li class="grid gap-3 rounded-md border border-border p-3">
        <div class="grid items-start gap-3 sm:grid-cols-[12rem_1fr_auto]">
          <TextField label={t('name')} bind:value={worker.name} mono maxlength={30} autocomplete="off" autocapitalize="off" spellcheck={false} required error={error(`workers.${i}.name`)} />
          <TextField label={t('command')} help={t('commandHelp')} bind:value={worker.command} mono autocomplete="off" autocapitalize="off" spellcheck={false} required error={error(`workers.${i}.command`)} />
          <button type="button" class="btn btn-ghost btn-icon max-sm:justify-self-end sm:mt-[1.55rem]" aria-label={name} title={name} onclick={() => remove(i)}><Icon name="trash" /></button>
        </div>
        <div class="grid items-start gap-3 sm:grid-cols-3">
          {@render amount(worker, i, 'count', t('count'))}
          {@render amount(worker, i, 'memory_mb', t('memory'))}
          {@render amount(worker, i, 'max_hours', t('hours'), t('hoursHelp'))}
        </div>
      </li>
    {/each}
  </ul>
  {#if workers.length < MAX_WORKERS}
    <div class="flex flex-wrap items-center gap-2 {workers.length ? 'mt-3' : ''}">
      <button type="button" data-add class="btn btn-sm" onclick={() => add('own')}><Icon name="plus" />{t('own')}</button>
      {#if php}<span class="ms-2 text-xs text-muted">{t('presets')}</span>{#each ['symfony', 'typo3', 'laravel'] as const as preset (preset)}<button type="button" class="btn btn-sm" onclick={() => add(preset)}>{t(preset)}</button>{/each}{/if}
    </div>
  {/if}
  {#if error('workers')}<p class="mt-2 text-xs text-danger" role="alert">{error('workers')}</p>{/if}
</div>
