<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import type { Snippet } from 'svelte';
  import ModuleNotice from '#lib/features/ai/ModuleNotice.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed, session } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Load from '#lib/ui/Load.svelte';
  import { aiSettingsOptions, noticeOf } from './queries.ts';

  const t = messages('assistant.gate', {
    missing: 'The assistant isn’t set up yet', ask: 'An owner has to do that in the settings.', setUp: 'It needs a provider and your consent.', noModule: 'The assistant can’t answer now', open: 'Set up the assistant',
    title: 'Before you start', accept: 'I understand, continue',
  });
  /** Shows its content once the assistant is set up and the person has read what leaves the server. */
  let { children: content }: { children: Snippet } = $props();
  const query = createQuery(aiSettingsOptions);
  const key = `bcp.ai-notice.${session.user?.id}`;
  let accepted = $state(read());

  function read(): string | null {
    try {
      return localStorage.getItem(key);
    } catch {
      return null;
    }
  }
  function accept(notice: string) {
    accepted = notice;
    try {
      localStorage.setItem(key, notice);
    } catch {
      // blocked storage: asks again next time
    }
  }
</script>

<Load {query} rows={4}>
  {#snippet children(settings)}
    {const notice = $derived(noticeOf(settings))}
    {#if settings.module !== 'ready'}
      <div class="grid gap-3 p-4"><h3 class="text-[15px] font-semibold">{t('noModule')}</h3><ModuleNotice state={settings.module} /></div>
    {:else if !settings.ready}
      <EmptyState icon="sparkles" heading="h3" title={t('missing')} text={allowed('updateAiSettings') ? t('setUp') : t('ask')}>
        {#if allowed('updateAiSettings')}<a class="btn" href="/agents/settings">{t('open')}</a>{/if}
      </EmptyState>
    {:else if notice && accepted !== notice}
      <div class="grid gap-3 p-4">
        <h3 class="text-[15px] font-semibold">{t('title')}</h3>
        <p class="text-[13px] whitespace-pre-line">{notice}</p>
        <div><button type="button" class="btn btn-primary" onclick={() => accept(notice)}>{t('accept')}</button></div>
      </div>
    {:else}{@render content()}{/if}
  {/snippet}
</Load>
