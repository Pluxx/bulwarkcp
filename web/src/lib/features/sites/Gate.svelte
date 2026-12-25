<script lang="ts">
  import type { Snippet } from 'svelte';
  import type { OperationId } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed, isCustomer } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Forbidden from '#lib/ui/Forbidden.svelte';

  const t = messages('sites.gate', { title: 'You have no access to this', text: 'Your role may look at this site but not at this part of it. An admin can change your role under Users.' });
  /** Shows a tab only to people who may use it, for addresses typed or shared by hand. */
  let { needs, children }: { needs: OperationId; children: Snippet } = $props();
</script>

{#if allowed(needs)}{@render children()}{:else if isCustomer()}<Forbidden />{:else}<div class="card"><EmptyState icon="lock" title={t('title')} text={t('text')} /></div>{/if}
