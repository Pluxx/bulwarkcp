<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Load from '#lib/ui/Load.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { browserName } from './browser.ts';
  import { tip } from '#lib/ui/tip.ts';

  type Session = Schemas['Session'];
  const t = messages('account.sessions', { label: 'Your sessions', device: 'Device', ip: 'IP address', signedIn: 'Signed in', seen: 'Last active', current: 'This one', end: 'Sign out', endLabel: 'Sign out {device}', ended: 'Session ended', actions: 'Actions' });
  const query = createQuery(() => ({ queryKey: keys.account.sessions, queryFn: () => ok(api.GET('/account/sessions')) }));

  async function end(session: Session) {
    await attempt(async () => {
      await ok(api.DELETE('/account/sessions/{id}', { params: { path: { id: session.id } } }));
      await queryClient.invalidateQueries({ queryKey: keys.account.sessions });
      toast(t('ended'), { type: 'success' });
    });
  }
  const columns: Column<Session>[] = [
    { key: 'device', label: t('device'), value: (s) => browserName(s.user_agent), cell: device },
    { key: 'ip', label: t('ip'), value: (s) => s.ip },
    { key: 'created', label: t('signedIn'), value: (s) => s.created_at, cell: created, from: 'md' },
    { key: 'seen', label: t('seen'), value: (s) => s.seen_at, cell: seen, from: 'sm' },
    { key: 'actions', label: t('actions'), quiet: true, cell: actions, num: true },
  ];
</script>

{#snippet device(session: Session)}<span class="font-medium" {...tip(session.user_agent)}>{browserName(session.user_agent)}</span>{#if session.current} <span class="badge badge-accent">{t('current')}</span>{/if}{/snippet}
{#snippet created(session: Session)}<Time at={session.created_at} />{/snippet}
{#snippet seen(session: Session)}<Time at={session.seen_at} />{/snippet}
{#snippet actions(session: Session)}{#if !session.current}<button type="button" class="btn btn-sm" aria-label={t('endLabel', { device: browserName(session.user_agent) })} onclick={() => end(session)}>{t('end')}</button>{/if}{/snippet}

<Load {query}>
  {#snippet children(rows)}<Table label={t('label')} {rows} {columns} key={(s) => s.id} sort={{ key: 'seen', down: true }} />{/snippet}
</Load>
