<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { chat } from './chat.svelte.ts';

  const t = messages('assistant.conversations', {
    none: 'No conversations yet', note: 'Conversations are deleted 30 days after their last question.', remove: 'Delete “{title}”', removeTitle: 'Delete this conversation?', removeBody: '“{title}” is deleted on this server at once.', action: 'Delete conversation', closed: 'can only be read',
  });
  let { onopen }: { onopen: () => void } = $props();
  const query = createQuery(() => ({ queryKey: keys.ai.conversations, queryFn: () => ok(api.GET('/ai/conversations')) }));

  async function open(id: number) {
    if (id !== chat.id && !(await attempt(async () => chat.open(await ok(api.GET('/ai/conversations/{id}', { params: { path: { id } } })))))) return;
    onopen();
  }
  async function remove({ id, title }: Schemas['AiConversation']) {
    if (!(await confirmAction({ title: t('removeTitle'), body: t('removeBody', { title }), action: t('action'), danger: true }))) return;
    await attempt(async () => {
      await ok(api.DELETE('/ai/conversations/{id}', { params: { path: { id } } }));
      if (chat.id === id) chat.open();
      await queryClient.invalidateQueries({ queryKey: keys.ai.conversations });
    });
  }
</script>

<Load {query}>
  {#snippet children(conversations)}
    {#if conversations.length === 0}<EmptyState icon="message" heading="h3" title={t('none')} />{:else}
      <ul class="divide-y divide-border">
        {#each conversations as conversation (conversation.id)}
          <li class="flex items-center gap-1 pe-2 {conversation.id === chat.id ? 'bg-surface-2' : ''}">
            <button type="button" class="min-w-0 flex-1 px-3 py-2 text-start hover:bg-surface-3 focus-visible:-outline-offset-2" onclick={() => open(conversation.id)}>
              <span class="block truncate text-[13px] font-medium">{conversation.title}</span><span class="block text-xs text-muted"><Time at={conversation.updated_at} />{#if conversation.closed}{' · '}{t('closed')}{/if}</span>
            </button>
            <button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('remove', { title: conversation.title })} onclick={() => remove(conversation)}><Icon name="trash" /></button>
          </li>
        {/each}
      </ul>
      <p class="p-3 text-xs text-muted">{t('note')}</p>
    {/if}
  {/snippet}
</Load>
