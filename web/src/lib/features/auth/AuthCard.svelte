<script lang="ts">
  import type { Snippet } from 'svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { session } from '#lib/session.svelte.ts';
  import { theme } from '#lib/theme.svelte.ts';
  import LanguageMenu from '#lib/shell/LanguageMenu.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Logo from '#lib/ui/Logo.svelte';

  const t = messages('auth.card', { theme: 'Switch between light and dark' });
  /** Frame of every page before the panel itself: one sheet in the middle. */
  let { title, text, wide = false, children, footer }: { title: string; text?: string; wide?: boolean; children: Snippet; footer?: Snippet } = $props();
</script>

<svelte:head><title>{title} · {session.hostname}</title></svelte:head>
<div class="flex min-h-dvh flex-col items-center justify-center gap-4 px-3 py-8">
  <header class="flex w-full {wide ? 'max-w-xl' : 'max-w-sm'} items-center gap-2.5">
    <Logo class="size-7" />
    <span class="text-[15px] font-semibold tracking-tight">BulwarkCP</span>
    <span class="min-w-0 truncate text-[13px] text-muted">{session.info?.hostname}</span>
    <span class="ms-auto"></span><LanguageMenu class="btn btn-ghost btn-sm btn-icon" />
    <button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('theme')} title={t('theme')} onclick={() => theme.set(theme.current === 'dark' ? 'light' : 'dark')}><Icon name={theme.current === 'dark' ? 'moon' : 'sun'} /></button>
  </header>
  <!-- the first field, or the sheet itself so screen readers announce the next step -->
  <main class="card w-full outline-none {wide ? 'max-w-xl' : 'max-w-sm'} p-6" tabindex="-1" {@attach (main) => (main.querySelector('input') ?? main).focus()}>
    <h1 class="text-[17px] font-semibold">{title}</h1>
    {#if text}<p class="mt-1 text-[13px] text-muted">{text}</p>{/if}
    <div class="mt-4">{@render children()}</div>
  </main>
  {#if footer}<footer class="w-full {wide ? 'max-w-xl' : 'max-w-sm'} text-[13px]">{@render footer()}</footer>{/if}
</div>
