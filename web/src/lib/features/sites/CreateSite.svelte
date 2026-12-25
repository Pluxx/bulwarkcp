<script lang="ts">
  import { limitReached } from '#lib/features/customer/limits.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';

  const t = messages('sites.create', { create: 'Create site' });
  /** The way to a new site, or why a customer can't have one more. */
  let { class: classes = '' }: { class?: string } = $props();
  const reached = $derived(limitReached('sites'));
</script>

{#if allowed('createSite')}
  {#if reached}<p class="text-xs text-muted sm:max-w-sm">{reached}</p>{:else}<a class="btn btn-primary {classes}" href="/sites/new"><Icon name="plus" />{t('create')}</a>{/if}
{/if}
