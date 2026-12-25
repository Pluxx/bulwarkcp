<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import CopyButton from './CopyButton.svelte';
  import Icon from './Icon.svelte';

  const t = messages('ui.secret', { once: 'Copy it now: it will not be shown again.', copy: 'Copy', download: 'Download', print: 'Print' });
  /** A secret or a list of codes that the server shows only this once. With `file`, its name, it can also be saved and printed. */
  let { label, value, note = t('once'), file }: { label: string; value: string | string[]; note?: string; file?: string } = $props();
  let taken = $state(false);
  const text = $derived(Array.isArray(value) ? value.join('\n') : value);

  function download() {
    taken = true;
    const url = URL.createObjectURL(new Blob([`${label} · ${location.host}\n\n${text}\n`], { type: 'text/plain' }));
    Object.assign(document.createElement('a'), { href: url, download: file }).click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }
</script>

<!-- Dialog asks before it closes over a secret that nobody took. -->
<section data-untaken={taken ? undefined : ''} class="print-sheet border border-warning" aria-label={label}>
  <div class="flex flex-wrap items-center gap-2 border-b border-border px-3 py-1.5 text-xs">
    <Icon name="triangle-alert" class="text-warning" />
    <p class="min-w-0 flex-1 basis-48"><strong class="font-semibold">{label}.</strong> {note}</p>
    <CopyButton value={text} label={t('copy')} text oncopied={() => (taken = true)} />
    {#if file}
      <button type="button" class="btn btn-sm" onclick={download}><Icon name="download" />{t('download')}</button>
      <button type="button" class="btn btn-sm" onclick={() => { taken = true; window.print(); }}>{t('print')}</button>
    {/if}
  </div>
  {#if Array.isArray(value)}
    <ul class="grid grid-cols-1 gap-x-6 gap-y-1 p-3 font-mono text-[13px] select-all sm:grid-cols-2">
      {#each value as code (code)}<li>{code}</li>{/each}
    </ul>
  {:else}
    <p class="p-3 font-mono text-[13px] break-all select-all">{value}</p>
  {/if}
</section>
