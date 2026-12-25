<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import AiSettingsForm from '#lib/features/agents/AiSettingsForm.svelte';
  import ModuleNotice from '#lib/features/ai/ModuleNotice.svelte';
  import ProviderList from '#lib/features/ai/ProviderList.svelte';
  import { aiSettingsOptions } from '#lib/features/assistant/queries.ts';
  import FeatureGate from '#lib/features/settings/FeatureGate.svelte';
  import { feature } from '#lib/session.svelte.ts';
  import Load from '#lib/ui/Load.svelte';

  const query = createQuery(() => ({ ...aiSettingsOptions(), enabled: feature('assistant') }));
</script>

<FeatureGate name="assistant" icon="sparkles">
  <Load {query} rows={6}>
    {#snippet children(settings)}
      <div class="grid max-w-3xl gap-4">
        <ModuleNotice state={settings.module} />
        {#if settings.providers.length}<ProviderList {settings} />{/if}
        {#if settings.module === 'ready'}<AiSettingsForm {settings} />{/if}
      </div>
    {/snippet}
  </Load>
</FeatureGate>
