<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import type { Schemas } from '#lib/api/types.ts';
  import GitAccess from '#lib/features/sites/GitAccess.svelte';
  import Load from '#lib/ui/Load.svelte';
  import { appGitOptions, type AppDetails } from './app.ts';
  import AppSettingsForm from './AppSettingsForm.svelte';

  let { details }: { details: AppDetails } = $props();
  const git = createQuery(() => ({ ...appGitOptions(details.app.site_id), enabled: details.config.source === 'git' }));
</script>

{#snippet settings(access?: Schemas['GitDeploy'])}
  <div class="grid items-start gap-4 xl:grid-cols-[minmax(0,48rem)_minmax(0,1fr)]">
    <AppSettingsForm {details} git={access} />
    {#if access}<GitAccess siteId={details.app.site_id} git={access} />{/if}
  </div>
{/snippet}
{#if details.config.source === 'git'}<Load query={git} rows={8}>{#snippet children(access)}{@render settings(access)}{/snippet}</Load>{:else}{@render settings()}{/if}
