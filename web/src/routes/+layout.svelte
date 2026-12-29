<script lang="ts">
  import '../app.css';
  import { createQuery, QueryClientProvider } from '@tanstack/svelte-query';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { confirm } from '#lib/confirm.svelte.ts';
  import { redirectFor } from '#lib/guard.ts';
  import { watchKeyboard } from '#lib/keyboard.ts';
  import { queryClient } from '#lib/query.ts';
  import { reauth } from '#lib/reauth.svelte.ts';
  import { session as current, sessionOptions } from '#lib/session.svelte.ts';
  import ConfirmDialog from '#lib/ui/ConfirmDialog.svelte';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import ReauthDialog from '#lib/ui/ReauthDialog.svelte';
  import Toasts from '#lib/ui/Toasts.svelte';
  import { watchTips } from '#lib/ui/tip.ts';
  import type { LayoutProps } from './$types';

  let { children }: LayoutProps = $props();
  const session = createQuery(() => sessionOptions, () => queryClient);
  const target = $derived(session.data && !current.staying && !current.leaving ? redirectFor(session.data.state, page.url.pathname, page.url.search, page.url.searchParams.get('next')) : undefined);

  $effect(watchKeyboard);
  $effect(watchTips);
  $effect(() => {
    if (target) void goto(target, { replace: true });
  });
</script>

<!-- "Back" can bring this page from memory. -->
<svelte:window onpageshow={({ persisted }) => persisted && current.leaving && location.reload()} />
{#if !current.leaving}
<QueryClientProvider client={queryClient}>
  {#if session.data}
    {#if !target}{@render children()}{/if}
  {:else if session.isError}
    <main class="grid min-h-dvh place-content-center"><ErrorState error={session.error} retry={() => session.refetch()} /></main>
  {/if}
  {#if confirm.current}{#key confirm.current}<ConfirmDialog question={confirm.current} />{/key}{/if}
  {#if reauth.open}<ReauthDialog />{/if}
  <Toasts />
</QueryClientProvider>
{/if}
