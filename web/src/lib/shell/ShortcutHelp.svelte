<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Switch from '#lib/ui/Switch.svelte';
  import { navigation } from './nav.ts';
  import { PAGE_KEYS, shortcuts } from './shortcuts.svelte.ts';

  const t = messages('shell.shortcuts', {
    title: 'Keyboard shortcuts', search: 'Search', jobs: 'Show or close the jobs', help: 'This overview', pages: 'Go to a page', pagesText: 'Press both keys one after the other.',
    single: 'Shortcuts of one or two letters', singleText: 'Turn them off if you control the computer by voice, or press keys by accident. Ctrl K always works.', actions: 'Everywhere',
  });
  const pages = navigation().flatMap(({ items }) => items).flatMap(({ id, label }) => (PAGE_KEYS[id] ? [{ label, keys: ['G', PAGE_KEYS[id].toUpperCase()] }] : []));
  const actions = [{ label: t('search'), keys: ['Ctrl', 'K'] }, { label: t('search'), keys: ['/'] }, { label: t('jobs'), keys: ['J'] }, { label: t('help'), keys: ['?'] }];
</script>

{#snippet list(rows: { label: string; keys: string[] }[])}
  <dl class="grid gap-x-8 gap-y-1.5 text-[13px] sm:grid-cols-2">
    {#each rows as { label, keys } (keys.join())}
      <div class="flex items-center justify-between gap-3"><dt>{label}</dt><dd class="flex gap-1">{#each keys as key (key)}<kbd class="kbd">{key}</kbd>{/each}</dd></div>
    {/each}
  </dl>
{/snippet}

<Dialog title={t('title')} onclose={() => (shortcuts.help = false)}>
  <div class="grid gap-5">
    <section class="grid gap-2"><h3 class="font-medium">{t('actions')}</h3>{@render list(actions)}</section>
    <section class="grid gap-2"><h3 class="font-medium">{t('pages')}</h3><p class="text-xs text-muted">{t('pagesText')}</p>{@render list(pages)}</section>
    <div class="grid gap-1 border-t border-border pt-4">
      <div class="flex flex-wrap items-center justify-between gap-2 text-[13px]"><span aria-hidden="true">{t('single')}</span><Switch label={t('single')} checked={shortcuts.on} onchange={(on) => shortcuts.set(on)} /></div>
      <p class="text-xs text-muted">{t('singleText')}</p>
    </div>
  </div>
</Dialog>
