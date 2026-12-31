<script lang="ts">
  import { page } from '$app/state';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed, session } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Logo from '#lib/ui/Logo.svelte';
  import LanguageMenu from './LanguageMenu.svelte';
  import { isCurrent, navigation } from './nav.ts';
  import { recentLinks } from './recentLinks.svelte.ts';
  import WaitingAgents from './WaitingAgents.svelte';
  import { tip } from '#lib/ui/tip.ts';

  const t = messages('shell.sidebar', { label: 'Sections', collapse: 'Collapse sidebar', expand: 'Expand sidebar', close: 'Close menu', home: 'BulwarkCP, overview', about: 'About and changelog', version: 'Version', recent: 'Recently opened' });
  let { open, onclose }: { open: boolean; onclose: () => void } = $props();

  const KEY = 'bcp.sidebar';
  const read = () => {
    try {
      return localStorage.getItem(KEY) === 'narrow';
    } catch {
      return false;
    }
  };
  /** Only icons, on wide screens. */
  let narrow = $state(read());
  let panel: HTMLElement;
  let waitingAgents = $state(0);
  const SHOWN = 4;
  const links = recentLinks();
  const recent = $derived(narrow && !open ? [] : links().slice(0, SHOWN));

  function toggle() {
    narrow = !narrow;
    try {
      localStorage.setItem(KEY, narrow ? 'narrow' : 'wide');
    } catch {
      // storage blocked: lasts until the page is closed
    }
  }
  $effect(() => {
    if (!open) return;
    const before = document.activeElement as HTMLElement | null;
    (panel.querySelector<HTMLElement>('[aria-current]') ?? panel.querySelector<HTMLElement>('nav a'))?.focus();
    return () => before?.focus();
  });
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
<div class="drawer-backdrop fixed inset-0 z-40 bg-black/40 lg:hidden {open ? 'is-open' : ''}" onclick={onclose}></div>
<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<aside
  id="sidebar"
  bind:this={panel}
  aria-label={t('label')}
  data-theme="dark"
  class="drawer fixed inset-y-0 start-0 z-50 flex w-[86vw] max-w-[280px] flex-col border-e border-border bg-bg text-fg shadow-modal lg:relative lg:overflow-clip lg:transition-[width] lg:duration-500 lg:ease-(--o-ease-both) lg:z-auto lg:max-w-none lg:shadow-none {open ? 'is-open' : ''} {narrow ? 'is-narrow lg:w-14.5' : 'lg:w-(--o-sidebar-w)'}"
  onkeydown={(event) => event.key === 'Escape' && open && onclose()}
>
  <div class="flex h-14 shrink-0 items-center gap-1.5 px-2.5">
    <button type="button" class="btn btn-ghost btn-icon shrink-0 max-lg:hidden" aria-label={narrow ? t('expand') : t('collapse')} onclick={toggle}>
      <Icon name={narrow ? 'panel-left-open' : 'panel-left-close'} />
    </button>
    <a href="/" class="nav-word shrink-0 rounded-md" aria-label={t('home')} data-tip={t('home')} onclick={onclose}><Logo /></a>
    <a href="/about" class="nav-word group ms-1 min-w-0 rounded-md px-1 whitespace-nowrap" {...tip(t('about'))} aria-current={page.url.pathname === '/about' ? 'page' : undefined} onclick={onclose}>
      <span class="block text-[15px] leading-5 font-semibold tracking-tight">BulwarkCP</span>{#if session.info?.version}<span class="block text-xs leading-4 text-subtle group-hover:underline"><span class="sr-only">{t('version')} </span>v {session.info.version}</span>{/if}
    </a>
    <button type="button" class="btn btn-ghost btn-icon ms-auto lg:hidden" aria-label={t('close')} onclick={onclose}><Icon name="x" /></button>
  </div>
  <nav class="nav-list min-h-0 flex-1 overflow-x-hidden overflow-y-auto px-2.5 py-2" aria-label={t('label')}>
    {#each navigation() as group, i (group.label ?? '')}
      {#if group.label}<h2 id="nav-{i}" class="nav-group px-2.5 pt-4 pb-1 text-xs font-medium tracking-normal whitespace-nowrap text-subtle"><span>{group.label}</span></h2>{/if}
      <ul class="flex flex-col gap-0.5" aria-labelledby={group.label ? `nav-${i}` : undefined}>
        {#each group.items as item (item.id)}
          <li>
            <a class="nav-row" href={item.id === 'coding' && waitingAgents ? '/coding/studio' : item.href} data-tip={narrow ? item.label : undefined} aria-current={isCurrent(item.href, page.url.pathname) ? (page.url.pathname === item.href ? 'page' : 'true') : undefined} onclick={onclose}>
              <Icon name={item.icon} /><span>{item.label}</span>{#if item.id === 'coding' && allowed('getCoding')}<WaitingAgents bind:count={waitingAgents} />{/if}
            </a>
          </li>
        {/each}
      </ul>
    {/each}
    {#if recent.length}
      <h2 id="nav-recent" class="nav-group px-2.5 pt-4 pb-1 text-xs font-medium tracking-normal whitespace-nowrap text-subtle"><span>{t('recent')}</span></h2>
      <ul class="flex flex-col gap-0.5" aria-labelledby="nav-recent">
        {#each recent as { id, href, title, icon } (id)}<li><a class="nav-row" {href} onclick={onclose}><Icon name={icon} /><span class="truncate">{title}</span></a></li>{/each}
      </ul>
    {/if}
  </nav>
  <!-- The top bar of a phone has no room for it. -->
  <div class="border-t border-border px-2.5 py-2 pb-[max(.5rem,env(safe-area-inset-bottom))] empty:hidden sm:hidden"><LanguageMenu named class="nav-row" /></div>
</aside>
