<script lang="ts">
  import { maskEmails } from '#lib/mask.ts';
  import Email from '#lib/ui/Email.svelte';
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { dateTime } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import { roleName } from './roles.ts';

  type OpenInvite = Schemas['OpenInvite'];
  const t = messages('users.invites', {
    title: 'Open invitations', text: 'Nobody has used these links yet.', setup: 'Setup link made on the server', until: '{role}, valid until {time}',
    revoke: 'Revoke', revokeOne: 'Revoke the invitation for {email}', revoked: 'Invitation revoked. Its link no longer works.',
  });
  const query = createQuery(() => ({ queryKey: keys.invites, queryFn: () => ok(api.GET('/invites')) }));
  const nameOf = (invite: OpenInvite) => maskEmails(invite.email) || t('setup');

  const revoke = (invite: OpenInvite) =>
    attempt(async () => {
      await ok(api.DELETE('/invites/{id}', { params: { path: { id: invite.id } } }));
      await queryClient.invalidateQueries({ queryKey: keys.invites });
      toast(t('revoked'), { type: 'success' });
    });
</script>

{#if query.data?.length}
  <section class="card mt-4" aria-labelledby="open-invites">
    <div class="border-b border-border px-4 py-2.5">
      <h2 id="open-invites" class="font-semibold">{t('title')}</h2>
      <p class="text-xs text-muted">{t('text')}</p>
    </div>
    <ul class="divide-y divide-border">
      {#each query.data as invite (invite.id)}
        <li class="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-2">
          <span class="min-w-0 flex-1 basis-48">
            <span class="block font-medium">{#if invite.email}<Email email={invite.email} />{:else}{nameOf(invite)}{/if}</span>
            <span class="block text-xs text-muted">{t('until', { role: roleName(invite.role), time: dateTime(invite.expires_at) })}</span>
          </span>
          <button type="button" class="btn btn-sm" aria-label={t('revokeOne', { email: nameOf(invite) })} onclick={() => void revoke(invite)}>{t('revoke')}</button>
        </li>
      {/each}
    </ul>
  </section>
{/if}
