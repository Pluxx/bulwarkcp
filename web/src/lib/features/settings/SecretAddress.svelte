<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { queryClient } from '#lib/query.ts';
  import { ensureIdentity } from '#lib/session.svelte.ts';
  import CopyButton from '#lib/ui/CopyButton.svelte';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Switch from '#lib/ui/Switch.svelte';
  import { entranceOptions } from './queries.ts';

  const t = messages('settings.entrance', {
    title: 'Secret address', off: 'Everybody whose address is allowed above can see the sign-in page.', on: 'Without this address, strangers get an empty page. Everybody opens it once in each browser. It hides the panel but replaces no password: whoever has the address sees the sign-in page.',
    later: 'It counts as soon as the panel has a host name or IP address.', copy: 'Copy address', renew: 'New address',
    onTitle: 'Hide the panel behind a secret address?', onBody: 'You stay signed in. Everybody else needs the new address, so pass it on. If you lose it, use the SSH tunnel or run “sudo bulwarkcp entrance” on the server. AI agents, webhooks and scripts with a token keep working. Send open invitations again.', onAction: 'Hide the panel',
    offTitle: 'Show the sign-in page again?', offBody: 'Scanners and strangers can then find the panel and try passwords.', offAction: 'Show it',
    renewTitle: 'Replace the secret address?', renewBody: 'The old address stops working, and so do all other browsers until they open the new one. Send open invitations again.', renewAction: 'Replace it',
  });
  const query = createQuery(entranceOptions);
  let saving = $state(false);

  async function change(body: Schemas['EntranceChange'], kind: 'on' | 'off' | 'renew') {
    if (!(await confirmAction({ title: t(`${kind}Title`), body: t(`${kind}Body`), action: t(`${kind}Action`), danger: kind !== 'on' }))) return;
    saving = true;
    await attempt(async () => {
      await ensureIdentity();
      queryClient.setQueryData(entranceOptions().queryKey, await ok(api.PUT('/settings/entrance', { body })));
    });
    saving = false;
  }
</script>

<Section title={t('title')}>
  {#snippet actions()}<Switch label={t('title')} checked={query.data?.enabled ?? false} disabled={saving || !query.data} onchange={(next) => change({ enabled: next }, next ? 'on' : 'off')} />{/snippet}
  {#if query.isError}<ErrorState error={query.error} retry={() => query.refetch()} />
  {:else}
    <div class="grid gap-3 px-4 pb-4 text-[13px] text-muted">
      <p>{query.data?.enabled ? t('on') : t('off')}</p>
      {#if query.data?.url}
        <div class="flex items-center gap-1 rounded-md border border-border bg-surface-2 ps-3 pe-1"><code class="min-w-0 flex-1 py-1.5 text-xs break-all text-fg select-all">{query.data.url}</code><CopyButton value={query.data.url} label={t('copy')} /></div>
      {:else if query.data?.enabled}<p>{t('later')}</p>{/if}
      {#if query.data?.enabled}<div><button type="button" class="btn btn-sm" disabled={saving} onclick={() => change({ enabled: true, renew: true }, 'renew')}>{t('renew')}</button></div>{/if}
    </div>
  {/if}
</Section>
