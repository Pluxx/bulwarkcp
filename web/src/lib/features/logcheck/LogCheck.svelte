<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { aiSettingsOptions } from '#lib/features/assistant/queries.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Load from '#lib/ui/Load.svelte';
  import SubTabs from '#lib/ui/SubTabs.svelte';
  import { logCheckOptions } from './logcheck.ts';
  import LogCheckResult from './LogCheckResult.svelte';
  import LogCheckSettings from './LogCheckSettings.svelte';

  const t = messages('logcheck', { parts: 'Parts of the log check', result: 'Result', settings: 'Settings' });
  const query = createQuery(logCheckOptions);
  const mayChange = $derived(allowed('updateLogCheck'));
  const ai = createQuery(() => ({ ...aiSettingsOptions(), enabled: mayChange }));
</script>

<Load {query} rows={8}>
  {#snippet children(page)}
    {#if mayChange}
      <SubTabs label={t('parts')} items={[{ id: 'result', label: t('result') }, { id: 'settings', label: t('settings') }]}>
        {#snippet children(open)}
          {#if open === 'result'}<LogCheckResult {page} />
          {:else}<Load query={ai} rows={6}>{#snippet children(settings)}<LogCheckSettings {page} ai={settings} />{/snippet}</Load>{/if}
        {/snippet}
      </SubTabs>
    {:else}<LogCheckResult {page} />{/if}
  {/snippet}
</Load>
