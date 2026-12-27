<script lang="ts">
  import { maskEmails } from '#lib/mask.ts';
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Job } from '#lib/api/types.ts';
  import { emails } from '#lib/emails.svelte.ts';
  import { stream } from '#lib/events/index.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { isOver, isPlanned, jobsPanel } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { toggleEmails } from '#lib/query.ts';
  import { allowed, logout, session } from '#lib/session.svelte.ts';
  import { motion } from '#lib/motion.svelte.ts';
  import { theme, type ThemeChoice } from '#lib/theme.svelte.ts';
  import { toastError } from '#lib/toast.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import type { IconName } from '#lib/ui/icons.ts';
  import Logo from '#lib/ui/Logo.svelte';
  import Menu from '#lib/ui/Menu.svelte';
  import AlertsButton from './AlertsButton.svelte';
  import LanguageMenu from './LanguageMenu.svelte';
  import TerminalsButton from './TerminalsButton.svelte';

  const t = messages('shell.top', {
    menu: 'Open menu', home: 'BulwarkCP, overview', search: 'Search or jump to…',
    jobs: 'Jobs', running: 'Jobs, 1 running|Jobs, {count} running', failed: 'Jobs, 1 failed|Jobs, {count} failed', theme: 'Theme', light: 'Light', dark: 'Dark', system: 'Like the system', motion: 'Animations', emails: 'Show email addresses',
    assistant: 'Assistant', account: 'Account', profile: 'Account and security', logout: 'Sign out', offline: 'Live updates are interrupted. Reconnecting.',
  });
  type Props = { menuOpen: boolean; onmenu: () => void; onsearch: () => void; assistantOpen: boolean; onassistant: () => void };
  let { menuOpen, onmenu, onsearch, assistantOpen, onassistant }: Props = $props();

  const jobs = createQuery(() => ({ queryKey: keys.jobs.list(), queryFn: () => ok(api.GET('/jobs')) }));
  const running = $derived((jobs.data ?? []).filter((job: Job) => !isOver(job.state) && !isPlanned(job)).length);
  const mac = navigator.platform.startsWith('Mac');
  const THEME_ICONS: Record<ThemeChoice, IconName> = { light: 'sun', dark: 'moon', system: 'monitor' };
</script>

<header class="safe-x z-30 flex h-14 shrink-0 items-center border-b border-border bg-surface px-1.5 max-sm:[&_.btn-icon]:min-w-[40px] sm:gap-1.5 sm:px-4">
  <button type="button" class="btn btn-ghost btn-icon lg:hidden" aria-label={t('menu')} aria-controls="sidebar" aria-expanded={menuOpen} onclick={onmenu}><Icon name="menu" /></button>
  <a href="/" class="flex shrink-0 items-center gap-2 rounded-md px-1 pointer-coarse:py-[8px] lg:hidden" aria-label={t('home')}>
    <Logo />
  </a>
  <button
    type="button"
    class="flex h-9 min-w-0 items-center gap-2 rounded-md border border-border-strong px-2.5 text-[13px] text-muted hover:border-fg hover:text-fg pointer-coarse:h-[44px] max-md:w-[40px] max-md:justify-center max-md:border-transparent max-md:px-0 md:w-80"
    aria-keyshortcuts={mac ? 'Meta+K' : 'Control+K'}
    onclick={onsearch}
    onpointerenter={() => void import('./Palette.svelte').catch(() => {})}
  >
    <Icon name="search" /><span class="flex-1 truncate text-start max-md:sr-only">{t('search')}</span>
    <span class="hidden items-center gap-0.5 md:flex" aria-hidden="true"><kbd class="kbd">{mac ? '⌘' : 'Ctrl'}</kbd><kbd class="kbd">K</kbd></span>
  </button>
  <div class="flex-1"></div>
  {#if stream.status === 'waiting'}
    <span class="text-warning" role="status" title={t('offline')}><Icon name="plug" /><span class="sr-only">{t('offline')}</span></span>
  {/if}
  {#if allowed('listTerminals')}<TerminalsButton />{/if}
  <button type="button" class="btn btn-ghost btn-icon relative" aria-label={jobsPanel.failed ? t('failed', { count: jobsPanel.failed }) : running ? t('running', { count: running }) : t('jobs')} title={t('jobs')} aria-expanded={jobsPanel.open} onclick={() => (jobsPanel.open ? jobsPanel.close() : jobsPanel.show())}>
    <Icon name={running ? 'loader' : 'layers'} class={running ? 'spin' : ''} />
    {#if jobsPanel.failed}<span class="absolute end-0.5 top-0.5 grid size-4 place-content-center rounded-sm bg-danger text-danger-fg" aria-hidden="true"><Icon name="x" class="size-3" /></span>
    {:else if running}<span class="absolute end-0.5 top-0.5 min-w-4 rounded-sm bg-accent-fill px-1 text-center text-[10px] leading-4 font-semibold text-accent-fg" aria-hidden="true">{running}</span>{/if}
  </button>
  <AlertsButton />
  {#if allowed('askAssistant')}
    <button type="button" class="btn btn-ghost btn-icon" aria-label={t('assistant')} title={t('assistant')} aria-expanded={assistantOpen} onclick={onassistant}><Icon name="sparkles" /></button>
  {/if}
  <Menu
    label={t('theme')}
    class="btn btn-ghost btn-icon max-sm:hidden"
    items={(['light', 'dark', 'system'] as const).map((choice) => ({ label: t(choice), icon: THEME_ICONS[choice], checked: theme.choice === choice, run: () => theme.set(choice) }))}
  >
    {#snippet trigger()}<Icon name={THEME_ICONS[theme.choice]} />{/snippet}
  </Menu>
  <LanguageMenu class="btn btn-ghost btn-icon max-sm:hidden" />
  <Menu
    label={t('account')}
    class="btn btn-ghost btn-icon"
    items={[
      { label: t('profile'), icon: 'key', href: '/account' },
      ...(['light', 'dark', 'system'] as const).map((choice, i) => ({ label: `${t('theme')}: ${t(choice)}`, icon: THEME_ICONS[choice], checked: theme.choice === choice, separated: i === 0, run: () => theme.set(choice) })),
      { label: t('motion'), icon: 'zap', checked: motion.on, toggle: true, separated: true, run: () => motion.toggle() },
      { label: t('emails'), icon: 'eye', checked: emails.shown, toggle: true, run: toggleEmails },
      { label: t('logout'), icon: 'log-out', separated: true, run: () => void logout().catch(toastError) },
    ]}
  >
    {#snippet trigger()}<Icon name="user" />{/snippet}
    {#snippet header()}
      <div class="border-b border-border px-2.5 py-2">
        <p class="truncate text-[13px] font-semibold">{maskEmails(session.user?.name ?? '')}</p>
        <p class="truncate text-xs text-muted">{maskEmails(session.user?.email ?? '')}</p>
      </div>
    {/snippet}
  </Menu>
</header>
