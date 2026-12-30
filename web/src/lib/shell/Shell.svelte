<script lang="ts">
  import { onMount, type Snippet } from 'svelte';
  import { afterNavigate } from '$app/navigation';
  import { page } from '$app/state';
  import { assistantPanel } from '#lib/assistant.svelte.ts';
  import { startEvents } from '#lib/events/index.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { announceJobs, jobsPanel, jobWindow } from '#lib/jobs.svelte.ts';
  import { recentlyOpened } from '#lib/recent.svelte.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { shortcuts } from './shortcuts.svelte.ts';
  import Sidebar from './Sidebar.svelte';
  import TopBar from './TopBar.svelte';

  const t = messages('shell', { skip: 'Skip to content' });
  let { children }: { children: Snippet } = $props();
  let menuOpen = $state(false);
  let searching = $state(false);
  let main: HTMLElement;

  onMount(() => {
    const stopEvents = startEvents();
    const stopToasts = announceJobs();
    if (allowed('subscribePush')) void import('#lib/features/notifications/wishes.svelte.ts').then(({ pushWishes }) => pushWishes.visit()).catch(() => {}); // the next visit tries again
    // So that Ctrl K opens at once: keys typed while it loads would be lost. Safari has no requestIdleCallback.
    const preload = setTimeout(() => void import('./Palette.svelte').catch(() => {}), 1000); // without a connection it is loaded when needed
    return () => {
      stopEvents();
      stopToasts();
      clearTimeout(preload);
    };
  });
  $effect(() => recentlyOpened.visit(page.url.pathname)); // afterNavigate misses the first page, which is there before the shell
  afterNavigate(({ type }) => {
    menuOpen = false;
    if (type !== 'enter') main.scrollTop = 0;
  });
  function shortcut(event: KeyboardEvent) {
    if ((event.ctrlKey || event.metaKey) && !event.shiftKey && !event.altKey && event.key.toLowerCase() === 'k') {
      event.preventDefault();
      searching = !searching;
    } else shortcuts.press(event, () => (searching = true));
  }
</script>

<svelte:window onkeydown={shortcut} />

<div class="flex h-[calc(100dvh-var(--keyboard))] overflow-x-clip bg-bg">
  <a
    href="#main"
    class="sr-only focus:not-sr-only focus:fixed focus:start-2 focus:top-2 focus:z-[200] focus:bg-accent-fill focus:px-3 focus:py-2 focus:text-accent-fg"
    onclick={(event) => {
      event.preventDefault();
      main.focus();
    }}>{t('skip')}</a
  >
  <Sidebar open={menuOpen} onclose={() => (menuOpen = false)} />
  <div class="flex min-w-0 flex-1 flex-col">
    <TopBar {menuOpen} onmenu={() => (menuOpen = !menuOpen)} onsearch={() => (searching = true)} assistantOpen={assistantPanel.open} onassistant={() => assistantPanel.toggle()} />
    <div class="safe-x flex min-h-0 flex-1">
      <!-- "relative": hidden texts far down belong to this scroll area; else the document gets a second scrollbar. -->
      <main id="main" tabindex="-1" bind:this={main} class="relative min-w-0 flex-1 overflow-x-hidden overflow-y-scroll outline-none">{@render children()}</main>
      {#if jobsPanel.open}{#await import('./JobsPanel.svelte') then { default: JobsPanel }}<JobsPanel />{/await}{/if}
      {#if assistantPanel.open && allowed('askAssistant')}{#await import('#lib/features/assistant/AssistantPanel.svelte') then { default: AssistantPanel }}<AssistantPanel onclose={() => assistantPanel.close()} />{/await}{/if}
    </div>
  </div>
</div>
{#if jobWindow.id !== undefined}{#await import('#lib/features/jobs/JobWindow.svelte') then { default: JobWindow }}<JobWindow id={jobWindow.id} />{/await}{/if}
{#if shortcuts.help}{#await import('./ShortcutHelp.svelte') then { default: ShortcutHelp }}<ShortcutHelp />{/await}{/if}
{#if searching}{#await import('./Palette.svelte') then { default: Palette }}<Palette onclose={() => (searching = false)} />{/await}{/if}
