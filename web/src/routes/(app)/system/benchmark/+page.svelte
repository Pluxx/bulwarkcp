<script lang="ts">
  import Benchmarks from '#lib/features/system/Benchmarks.svelte';
  import Probe from '#lib/features/system/Probe.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import SubTabs from '#lib/ui/SubTabs.svelte';

  const t = messages('system.benchmarkTabs', { label: 'Kinds of tests', once: 'Once', repeated: 'Repeated' });
</script>

{#if allowed('getProbe')}
  <SubTabs label={t('label')} items={(['once', 'repeated'] as const).map((id) => ({ id, label: t(id) }))}>
    {#snippet children(tab)}{#if tab === 'once'}<Benchmarks />{:else}<Probe />{/if}{/snippet}
  </SubTabs>
{:else}<Benchmarks />{/if}
