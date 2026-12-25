<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import AiSettingsForm from '#lib/features/agents/AiSettingsForm.svelte';
  import { aiSettingsOptions } from '#lib/features/assistant/queries.ts';
  import FeatureGate from '#lib/features/settings/FeatureGate.svelte';
  import { feature } from '#lib/session.svelte.ts';
  import Load from '#lib/ui/Load.svelte';

  const query = createQuery(() => ({ ...aiSettingsOptions(), enabled: feature('assistant') }));
</script>

<FeatureGate name="assistant" icon="sparkles"><Load {query} rows={6}>{#snippet children(settings)}<AiSettingsForm {settings} />{/snippet}</Load></FeatureGate>
