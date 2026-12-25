<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import AccessSettings from '#lib/features/settings/AccessSettings.svelte';
  import { settingsOptions } from '#lib/features/settings/queries.ts';
  import Load from '#lib/ui/Load.svelte';

  const query = createQuery(settingsOptions);
</script>

<Load {query} rows={6}>{#snippet children(settings)}<AccessSettings {settings} />{/snippet}</Load>
