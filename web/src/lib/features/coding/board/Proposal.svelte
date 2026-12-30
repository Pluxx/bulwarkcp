<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { errorText } from '#lib/toast.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import { httpsLink } from './board.ts';

  const t = messages('coding.board.proposal', { pull: 'Here you can open a pull request for the branch {branch}, once it is pushed:', merge: 'Here you can open a merge request for the branch {branch}, once it is pushed:', newTab: '(opens in a new tab)' });
  /** The address comes from the saved connection. Nobody but the person opens it. */
  let { card }: { card: number } = $props();
  const query = createQuery(() => ({ queryKey: keys.card(card, 'proposal'), queryFn: () => ok(api.GET('/coding/cards/{id}/proposal', { params: { path: { id: card } } })), staleTime: 0, gcTime: 0 }));
  const url = $derived(httpsLink(query.data?.url ?? ''));
</script>

{#if query.isError}<p class="text-[13px] text-muted">{errorText(query.error)}</p>
{:else if url && query.data}
  <div class="grid gap-1 text-[13px]">
    <p>{t(url.includes('/-/merge_requests/') ? 'merge' : 'pull', { branch: query.data.branch })}</p>
    <p><a class="link break-all" href={url} target="_blank" rel="noopener noreferrer">{url}<Icon name="external-link" class="ms-1 inline size-3.5" /><span class="sr-only">{t('newTab')}</span></a></p>
  </div>
{/if}
