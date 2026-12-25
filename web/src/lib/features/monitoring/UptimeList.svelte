<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { sitesOptions } from '#lib/features/sites/queries.ts';
  import { number, period } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Menu from '#lib/ui/Menu.svelte';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import { skippedText } from '#lib/features/sites/skipped.ts';
  import { unwatched, uptimeOptions } from './uptime.ts';
  import UptimeForm from './UptimeForm.svelte';

  type Check = Schemas['UptimeCheck'];
  const t = messages('uptime', {
    label: 'Uptime checks', filter: 'Filter checks', url: 'Address', state: 'State', site: 'Site', answer: 'Answer time', every: 'Every', checked: 'Checked', actions: 'Actions', more: 'Actions for {url}',
    waiting: 'Not checked yet', off: 'Off', ms: '{ms} ms', looks: 'Looks for “{keyword}”', add: 'Add check', none: 'No uptime checks', noneText: 'The server calls an address regularly and alerts you when it doesn’t answer.',
    edit: 'Change', remove: 'Delete', removeTitle: 'Delete the check of {url}?', removeBody: 'It is no longer watched, and an open alert about it closes. The site itself isn’t touched.', removeAction: 'Delete check', removed: 'Uptime check deleted',
    missing: 'One site has no check.|{count} sites have no check.', addAll: 'Add the missing checks', added: 'Check added for one site|Check added for {count} sites', skipped: 'These sites got no check:',
  });
  const query = createQuery(uptimeOptions);
  const sites = createQuery(() => sitesOptions());
  let editing = $state.raw<{ check?: Check }>();
  /** The page of a site links here to add its first check. */
  const wanted = $derived(sites.data?.find(({ id }) => id === Number(page.url.searchParams.get('site'))));
  const missing = $derived(sites.data && query.data ? unwatched(sites.data, query.data) : []);
  let busy = $state(false);
  let skipped = $state('');
  async function addMissing() {
    if (busy) return;
    busy = true;
    await attempt(async () => {
      const result = await ok(api.POST('/uptime/missing'));
      skipped = skippedText(result.skipped, sites.data);
      if (result.added.length) toast(t('added', { count: result.added.length }), { type: 'success' });
      await queryClient.invalidateQueries({ queryKey: keys.uptime });
    });
    busy = false;
  }
  function close() {
    editing = undefined;
    if (page.url.search) void goto(page.url.pathname, { replace: true, reset: false });
  }

  const nameOf = (check: Check) => sites.data?.find((site) => site.id === check.site_id)?.name ?? '';
  async function remove(check: Check) {
    if (!(await confirmAction({ title: t('removeTitle', { url: check.url }), body: t('removeBody'), action: t('removeAction'), danger: true }))) return;
    await attempt(async () => {
      await ok(api.DELETE('/uptime/{id}', { params: { path: { id: check.id } } }));
      await queryClient.invalidateQueries({ queryKey: keys.uptime });
      toast(t('removed'), { type: 'success' });
    });
  }
  const columns = $derived<Column<Check>[]>([
    { key: 'url', label: t('url'), value: (c) => `${c.url} ${c.keyword} ${c.last_error}`, cell: address },
    { key: 'state', label: t('state'), value: (c) => (c.enabled ? ['down', 'unknown', 'up'].indexOf(c.state) : 3), cell: status },
    { key: 'site', label: t('site'), value: nameOf, from: 'md' },
    { key: 'answer', label: t('answer'), value: (c) => c.last_ms || null, cell: answer, num: true, from: 'sm' },
    { key: 'every', label: t('every'), value: (c) => c.interval_s, cell: every, num: true, from: 'lg' },
    { key: 'checked', label: t('checked'), value: (c) => c.checked_at, cell: checked, from: 'md' },
    ...(allowed('updateUptime') ? [{ key: 'actions', label: t('actions'), quiet: true, cell: actions, num: true }] : []),
  ]);
</script>

{#snippet address(check: Check)}
  <p class="font-medium break-all">{check.url}</p>
  {#if check.enabled && check.state === 'down' && check.last_error}<p class="text-xs text-danger">{check.last_error}</p>{:else if check.keyword}<p class="text-xs text-muted">{t('looks', { keyword: check.keyword })}</p>{/if}
{/snippet}
{#snippet status(check: Check)}{#if !check.enabled}<State state="disabled" label={t('off')} />{:else}<State state={check.state} label={check.state === 'unknown' ? t('waiting') : undefined} />{/if}{/snippet}
{#snippet answer(check: Check)}{check.last_ms ? t('ms', { ms: number(check.last_ms) }) : '–'}{/snippet}
{#snippet every(check: Check)}{period(check.interval_s)}{/snippet}
{#snippet checked(check: Check)}<Time at={check.checked_at} />{/snippet}
{#snippet actions(check: Check)}
  <Menu label={t('more', { url: check.url })} items={[{ label: t('edit'), icon: 'pencil', run: () => (editing = { check }) }, { label: t('remove'), icon: 'trash', danger: true, separated: true, run: () => void remove(check) }]} />
{/snippet}
{#snippet add()}{#if allowed('createUptime')}<button type="button" class="btn btn-sm btn-primary" onclick={() => (editing = {})}><Icon name="plus" />{t('add')}</button>{/if}{/snippet}

{#if missing.length && allowed('addMissingUptime')}
  <Notice>{t('missing', { count: missing.length })} <button type="button" class="link" aria-busy={busy} onclick={addMissing}>{t('addAll')}</button></Notice>
{/if}
{#if skipped}<Notice type="warning"><p class="font-medium">{t('skipped')}</p><p class="whitespace-pre-line">{skipped}</p></Notice>{/if}
<Load {query}>
  {#snippet children(rows)}
    <Table label={t('label')} {rows} {columns} key={(c) => c.id} filter={rows.length ? t('filter') : undefined} sort={{ key: 'state', down: false }} toolbar={rows.length ? add : undefined}>
      {#snippet empty()}<EmptyState icon="timer" title={t('none')} text={t('noneText')}>{@render add()}</EmptyState>{/snippet}
    </Table>
  {/snippet}
</Load>
{#if editing || (wanted && allowed('createUptime'))}<UptimeForm check={editing?.check} site={editing ? undefined : wanted} onclose={close} />{/if}
