<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import GeneralSettings from '#lib/features/settings/GeneralSettings.svelte';
  import { settingsOptions } from '#lib/features/settings/queries.ts';
  import Load from '#lib/ui/Load.svelte';

  const query = createQuery(settingsOptions);
</script>

<Load {query} rows={6}>{#snippet children(settings)}<GeneralSettings {settings} />{/snippet}</Load>
