<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { ApiError } from '#lib/api/client.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Load from '#lib/ui/Load.svelte';
  import ChangeCard from './ChangeCard.svelte';
  import { changeOptions } from './queries.ts';

  const t = messages('changes.one', { gone: 'This proposal doesn’t exist any more, or you have no access to its site.' });
  /** A proposal named by the assistant or in the address of the page. */
  let { id, ondecided }: { id: number; ondecided?: () => void } = $props();
  const query = createQuery(() => changeOptions(id));
</script>

{#if query.error instanceof ApiError && query.error.status === 404}<p class="text-[13px] text-muted">{t('gone')}</p>
{:else}<Load {query} rows={3}>{#snippet children(change)}<ChangeCard {change} {ondecided} />{/snippet}</Load>{/if}
