<script lang="ts">
  import { createQuery, keepPreviousData } from '@tanstack/svelte-query';
  import { goto } from '$app/navigation';
  import { api, ok } from '#lib/api/client.ts';
  import { limitReached } from '#lib/features/customer/limits.ts';
  import { sitesOptions } from '#lib/features/sites/queries.ts';
  import { localPath } from '#lib/guard.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { jobsPanel } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { allowed, logout } from '#lib/session.svelte.ts';
  import { theme } from '#lib/theme.svelte.ts';
  import { toastError } from '#lib/toast.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import type { IconName } from '#lib/ui/icons.ts';
  import { fadeCopy } from '#lib/ui/motion.ts';
  import { afterTyping } from '#lib/ui/typed.svelte.ts';
  import { navigation } from './nav.ts';
  import { places, siteParts, wordsOf } from './places.ts';
  import { recentLinks } from './recentLinks.svelte.ts';
  import { shortcuts } from './shortcuts.svelte.ts';

  const t = messages('palette', { close: 'Close search',
    label: 'Search and commands', placeholder: 'Search, or type “logs” or “restart”…', results: 'Results', none: 'Nothing found for “{query}”',
    create: 'Create site', jobs: 'Show jobs', account: 'Account and security', light: 'Use the light theme', dark: 'Use the dark theme', logout: 'Sign out', goTo: 'Go to', action: 'Action', site: 'Site', recent: 'Recently opened', shortcuts: 'Keyboard shortcuts', shortcutsWords: 'keys hotkeys help',
    accountWords: 'password 2fa two factor passkey sessions', logoutWords: 'log out logout',
  });
  type Entry = { id: string; title: string; detail: string; icon: IconName; run: () => void; /** Also found by these. */ words?: string };
  let { onclose }: { onclose: () => void } = $props();
  const uid = $props.id();

  const HIT_ICONS: Record<string, IconName> = { site: 'globe', stack: 'docker', database: 'database', certificate: 'certificate', user: 'user', setting: 'settings', backup: 'archive' };
  let query = $state('');
  let settled = $state('');
  let selected = $state(0);

  afterTyping(() => query, (text) => (settled = text), 120);
  const hits = createQuery(() => ({
    queryKey: keys.search(settled), queryFn: ({ signal }) => ok(api.GET('/search', { params: { query: { q: settled } }, signal })),
    enabled: settled.length > 1, placeholderData: keepPreviousData, gcTime: 30_000,
  }));

  const sites = createQuery(() => sitesOptions());
  const open = (href: string) => () => void goto(href);
  const recent = recentLinks();
  const actions = $derived<Entry[]>([
    ...(allowed('createSite') && !limitReached('sites') ? [{ id: 'create', title: t('create'), detail: t('action'), icon: 'plus' as const, run: open('/sites/new') }] : []),
    ...navigation().flatMap(({ items }) => items).map((item) => ({ id: item.id, title: item.label, detail: t('goTo'), icon: item.icon, run: open(item.href), words: wordsOf(item.id) })),
    { id: 'account', title: t('account'), detail: t('goTo'), icon: 'key', run: open('/account'), words: t('accountWords') },
    { id: 'jobs', title: t('jobs'), detail: t('action'), icon: 'layers', run: () => jobsPanel.show() },
    theme.current === 'dark'
      ? { id: 'theme', title: t('light'), detail: t('action'), icon: 'sun', run: () => theme.set('light') }
      : { id: 'theme', title: t('dark'), detail: t('action'), icon: 'moon', run: () => theme.set('dark') },
    { id: 'shortcuts', title: t('shortcuts'), detail: t('action'), icon: 'terminal', run: () => (shortcuts.help = true), words: t('shortcutsWords') },
    { id: 'logout', title: t('logout'), detail: t('action'), icon: 'log-out', run: () => void logout().catch(toastError), words: t('logoutWords') },
  ]);
  const entries = $derived.by<Entry[]>(() => {
    const words = query.toLowerCase().split(/\s+/).filter(Boolean);
    const all: Entry[] = words.length ? [...actions, ...places().map(({ href, ...place }) => ({ ...place, id: `place-${place.id}`, detail: t('goTo'), run: open(href) }))] : [...recent().slice(0, 5).map(({ href, ...link }) => ({ ...link, id: `recent-${link.id}`, detail: t('recent'), run: open(href) })), ...actions];
    // Titles before other words, so that "settings" is the page of that name. From the start of a word: "log out" isn't "About and changelog".
    const inTitle = (entry: Entry) => words.every((word) => ` ${entry.title.toLowerCase()}`.includes(` ${word}`));
    const own = all.filter((entry) => words.every((word) => `${entry.title} ${entry.words ?? ''}`.toLowerCase().includes(word)));
    const { sites: named, parts } = siteParts(words, sites.data ?? []);
    const entry = ({ href, run, ...part }: (typeof parts)[number], detail = href ? t('goTo') : t('action')): Entry => ({ ...part, detail, run: href ? open(href) : run! });
    const found = settled.length > 1 && words.length ? (hits.data ?? []).filter(({ href }) => !named.some((site) => site.href === href)) : [];
    // What the server finds comes last: it arrives later and must not move what somebody is about to choose.
    return [...own.filter(inTitle), ...named.map((site) => entry(site, t('site'))), ...own.filter((one) => !inTitle(one)), ...parts.map((part) => entry(part)), ...found.map((hit, i) => ({ id: `hit-${i}`, title: hit.title, detail: hit.detail, icon: HIT_ICONS[hit.type] ?? 'search', run: open(localPath(hit.href)) }))];
  });
  $effect.pre(() => {
    void query;
    selected = 0;
  });

  function choose(entry: Entry | undefined) {
    if (!entry) return;
    onclose();
    entry.run();
  }
  function onkeydown(event: KeyboardEvent) {
    if (event.isComposing) return; // Enter and the arrows belong to the input of Chinese, Japanese or Korean then
    const step = { ArrowDown: 1, ArrowUp: -1 }[event.key];
    if (step && entries.length) {
      event.preventDefault();
      selected = (selected + step + entries.length) % entries.length;
      document.getElementById(`${uid}-${selected}`)?.scrollIntoView({ block: 'nearest' });
    } else if (event.key === 'Enter') {
      event.preventDefault();
      choose(entries[selected]);
    }
  }
  function show(dialog: HTMLDialogElement) {
    dialog.showModal();
    return () => {
      dialog.close();
      fadeCopy(dialog);
    };
  }
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
<dialog class="modal is-search max-w-xl sm:mt-[10dvh]" aria-label={t('label')} {@attach show} oncancel={(event) => { event.preventDefault(); onclose(); }} onclick={(event) => event.target === event.currentTarget && onclose()}>
  <div class="flex items-center gap-2 border-b border-border px-3">
    <Icon name="search" class="text-muted" />
    <input
      class="h-12 min-w-0 flex-1 bg-transparent text-[15px] outline-none focus-visible:outline-none"
      role="combobox" aria-expanded="true" aria-controls="{uid}-list" aria-autocomplete="list" aria-label={t('label')} aria-activedescendant={entries.length ? `${uid}-${selected}` : undefined}
      placeholder={t('placeholder')} autocomplete="off" spellcheck="false" maxlength="100" bind:value={query} {onkeydown}
    />
    <kbd class="kbd" aria-hidden="true">Esc</kbd>
    <button type="button" class="btn btn-ghost btn-sm btn-icon -me-2 pointer-fine:hidden" aria-label={t('close')} onclick={onclose}><Icon name="x" /></button>
  </div>
  <ul id="{uid}-list" role="listbox" aria-label={t('results')} class="max-h-[min(60dvh,calc(100dvh-var(--keyboard)-4rem))] min-h-0 overflow-y-auto p-1">
    {#each entries as entry, i (entry.id)}
      <!-- svelte-ignore a11y_click_events_have_key_events -->
      <li id="{uid}-{i}" role="option" aria-selected={i === selected} class="menu-item cursor-pointer" onclick={() => choose(entry)} onpointermove={() => (selected = i)}>
        <Icon name={entry.icon} /><span class="min-w-0 truncate">{entry.title}</span><span class="ms-auto truncate text-xs text-subtle">{entry.detail}</span>
      </li>
    {/each}
  </ul>
  <p class="px-4 text-[13px] text-muted {entries.length ? 'sr-only' : 'pb-4'}" role="status">{entries.length ? '' : t('none', { query })}</p>
</dialog>
