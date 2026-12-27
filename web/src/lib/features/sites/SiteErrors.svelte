<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import FeatureGate from '#lib/features/settings/FeatureGate.svelte';
  import { number } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { run } from './actions.ts';
  import { openSite } from './site.ts';

  const t = messages('sites.errors', {
    about: 'Equal errors are counted together. Values and addresses in the messages are masked.', checked: 'Last look:', look: 'Look now', which: 'State of the errors', open: 'Open', done: 'Done', ignored: 'Ignored', tab: '{state} ({count})', title: 'Errors',
    level: 'Level', fatal: 'Fatal', error: 'Error', warning: 'Warning', message: 'Error', count: 'Count', last: 'Last seen', actions: 'Actions', php: 'PHP', web: 'Web server', app: 'App', fresh: 'New since the last deploy',
    markDone: 'Mark as done', ignore: 'Ignore', reopen: 'Open again', help: 'A done error opens again when it comes back. An ignored one stays ignored.',
    noneOpen: 'No open errors', noneOpenText: 'New errors show up here within an hour.', noneDone: 'Nothing marked as done', noneIgnored: 'Nothing ignored', never: 'The logs have not been read yet',
  });
  type SiteError = Schemas['SiteError'];
  const STATES = ['open', 'done', 'ignored'] as const;
  const { id } = openSite()();
  const params = { path: { site_id: id } };
  const key = keys.sites.sub(id, 'errors');
  const query = createQuery(() => ({ queryKey: key, queryFn: () => ok(api.GET('/sites/{site_id}/errors', { params })), enabled: allowed('listSiteErrors') }));
  let shown = $state<SiteError['state']>('open');
  let busy = $state(false);

  async function mark({ id: error_id }: SiteError, state: SiteError['state']) {
    busy = true;
    await attempt(async () => {
      await ok(api.PUT('/sites/{site_id}/errors/{error_id}', { params: { path: { site_id: id, error_id } }, body: { state } }));
      await queryClient.invalidateQueries({ queryKey: key });
    });
    busy = false;
  }
  const LEVELS = { fatal: 'critical', error: 'error', warning: 'warning' } as const;
  const RANK = { fatal: 0, error: 1, warning: 2 };
  // Derived: the feature may be switched on while this page is open, and with it the right to mark errors.
  const columns = $derived<Column<SiteError>[]>([
    { key: 'message', label: t('message'), value: ({ message }) => message, cell: message },
    { key: 'level', label: t('level'), value: ({ level }) => RANK[level], cell: level },
    { key: 'count', label: t('count'), value: ({ count }) => count, cell: count, num: true, from: 'sm' },
    { key: 'last', label: t('last'), value: ({ last_at }) => last_at, cell: last, from: 'md' },
    ...(allowed('setSiteError') ? [{ key: 'actions', label: t('actions'), cell: actions, quiet: true, from: 'md' as const }] : []),
  ]);
</script>

{#snippet message(error: SiteError)}
  <div class="grid gap-0.5 whitespace-normal">
    <span class="line-clamp-4 [overflow-wrap:anywhere]">{error.message}</span>
    <span class="text-xs text-muted">{t(error.kind)}{#if error.place}{' · '}<span class="font-mono break-all">{error.place}</span>{/if}</span>
    {#if error.since_deploy}<span class="badge badge-info h-auto min-h-5.5 justify-self-start py-0.5 whitespace-normal [overflow-wrap:anywhere]"><Icon name="git-branch" />{t('fresh')}</span>{/if}
  </div>
{/snippet}
{#snippet level(error: SiteError)}<State state={LEVELS[error.level]} label={t(error.level)} />{/snippet}
{#snippet count(error: SiteError)}{number(error.count)}{/snippet}
{#snippet last(error: SiteError)}<span class="whitespace-nowrap"><Time at={error.last_at} /></span>{/snippet}
{#snippet actions(error: SiteError)}
  <div class="flex flex-wrap gap-1 lg:flex-nowrap md:justify-end">
    {#if error.state === 'open'}
      <button type="button" class="btn btn-sm" aria-label="{t('markDone')}: {error.message}" disabled={busy} onclick={() => mark(error, 'done')}><Icon name="check" />{t('markDone')}</button>
      <button type="button" class="btn btn-ghost btn-sm" aria-label="{t('ignore')}: {error.message}" disabled={busy} onclick={() => mark(error, 'ignored')}>{t('ignore')}</button>
    {:else}<button type="button" class="btn btn-sm" aria-label="{t('reopen')}: {error.message}" disabled={busy} onclick={() => mark(error, 'open')}><Icon name="rotate-ccw" />{t('reopen')}</button>{/if}
  </div>
{/snippet}

<FeatureGate name="errors" icon="circle-alert">
  <p class="text-[13px] text-muted">{t('about')} {#if allowed('setSiteError')}{t('help')}{/if}</p>
  <Load {query}>
    {#snippet children({ errors, checked_at })}
      {const rows = $derived(errors.filter(({ state }) => state === shown))}
      <div class="flex flex-wrap items-center gap-x-3 gap-y-2">
        <div class="segmented" role="group" aria-label={t('which')}>
          {#each STATES as state (state)}<button type="button" aria-pressed={shown === state} onclick={() => (shown = state)}>{t('tab', { state: t(state), count: errors.filter((error) => error.state === state).length })}</button>{/each}
        </div>
        <span class="ms-auto"></span>
        {#if checked_at}<p class="text-xs text-muted">{t('checked')} <Time at={checked_at} /></p>{/if}
        {#if allowed('readSiteErrors')}<button type="button" class="btn btn-sm" onclick={() => run(ok(api.POST('/sites/{site_id}/errors', { params })))}><Icon name="refresh" />{t('look')}</button>{/if}
      </div>
      {#key shown}
        <Table label="{t('title')}: {t(shown)}" {rows} {columns} key={(error) => error.id} nameOf={(error) => error.message} step={50}>
          {#snippet empty()}<EmptyState icon={checked_at ? 'circle-check' : 'clock'} title={t(!checked_at ? 'never' : shown === 'open' ? 'noneOpen' : shown === 'done' ? 'noneDone' : 'noneIgnored')} text={shown === 'open' ? t('noneOpenText') : undefined} />{/snippet}
        </Table>
      {/key}
    {/snippet}
  </Load>
</FeatureGate>
