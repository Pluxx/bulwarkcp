<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';

  type Ban = Schemas['Ban'];
  const t = messages('firewall.bans', {
    title: 'Blocked addresses', label: 'List of blocked addresses', filter: 'Filter addresses', address: 'Address', reason: 'Reason', since: 'Since', until: 'Until', actions: 'Actions',
    summary: 'one address blocked now|{count} addresses blocked now', recent: 'one in the last 24 hours|{count} in the last 24 hours', more: 'The list shows the newest {count}.',
    ssh: 'Failed SSH sign-ins', panel: 'Failed panel sign-ins', probes: 'Scanned for security holes', by: 'by {tool}', remove: 'Unblock', removeLabel: 'Unblock {address}', removed: '{address} may connect again',
    none: 'Nobody is blocked', noneText: 'Whoever keeps failing to sign in shows up here.',
    block: 'Block scans for security holes', blockHelp: 'After five requests in ten minutes for things such as /.env or /.git/config that a website doesn’t have. Browsers, search engines and visitors behind a proxy never count.', blockOn: 'Scans are now blocked', blockOff: 'Scans are no longer blocked',
    noTool: 'Nothing blocks attackers yet', noToolText: 'fail2ban blocks addresses that keep guessing passwords over SSH or for the panel, or search websites for holes. CrowdSec watches only SSH, but also blocks known attackers and needs more memory.', install: 'Open Components',
  });
  const NAMES = { fail2ban: 'fail2ban', crowdsec: 'CrowdSec' };
  const query = createQuery(() => ({ queryKey: keys.bans, queryFn: () => ok(api.GET('/firewall/bans')) }));
  const reasonOf = ({ reason }: Ban) => (reason === 'sshd' || reason.startsWith('crowdsecurity/ssh') ? t('ssh') : reason === 'bulwarkcp-panel' ? t('panel') : reason === 'bulwarkcp-probes' ? t('probes') : reason);

  const remove = (address: string) =>
    attempt(async () => {
      await ok(api.POST('/firewall/bans/remove', { body: { address } }));
      toast(t('removed', { address }), { type: 'success' });
      await queryClient.invalidateQueries({ queryKey: keys.bans });
    });
  let saving = $state(false);
  /** Draws the box again, also when the answer is the same as before. */
  let round = $state(0);
  async function block(enabled: boolean) {
    saving = true;
    if (await attempt(() => ok(api.PUT('/firewall/bans/probes', { body: { enabled } })))) toast(t(enabled ? 'blockOn' : 'blockOff'), { type: 'success' });
    await queryClient.invalidateQueries({ queryKey: keys.bans });
    saving = false;
    round++;
  }
  const columns = $derived<Column<Ban>[]>([
    { key: 'address', label: t('address'), value: (ban) => ban.address, cell: address },
    { key: 'reason', label: t('reason'), value: reasonOf, cell: reason, from: 'sm' },
    { key: 'since', label: t('since'), value: (ban) => ban.since, cell: since, from: 'md' },
    { key: 'until', label: t('until'), value: (ban) => ban.until, cell: until, from: 'sm' },
    ...(allowed('removeBan') ? [{ key: 'actions', label: t('actions'), quiet: true, num: true, cell: actions }] : []),
  ]);
</script>

{#snippet address(ban: Ban)}<span class="font-mono text-xs break-all">{ban.address}</span>{/snippet}
{#snippet reason(ban: Ban)}{reasonOf(ban)} <span class="text-xs text-muted">{t('by', { tool: NAMES[ban.tool] })}</span>{/snippet}
{#snippet since(ban: Ban)}<Time at={ban.since} />{/snippet}
{#snippet until(ban: Ban)}<Time at={ban.until} />{/snippet}
{#snippet actions(ban: Ban)}<button type="button" class="btn btn-sm" aria-label={t('removeLabel', { address: ban.address })} onclick={() => remove(ban.address)}>{t('remove')}</button>{/snippet}

<section class="grid gap-2" aria-labelledby="bans-title">
  <h2 id="bans-title" class="text-[15px] font-semibold">{t('title')}</h2>
  <Load {query} rows={3}>
    {#snippet children(report)}
      {#if !report.tools.length}
        <EmptyState heading="h3" icon="shield" title={t('noTool')} text={t('noToolText')}>
          {#if allowed('installComponent')}<a class="btn btn-sm" href="/system/components?tab=tools">{t('install')}</a>{/if}
        </EmptyState>
      {:else}
        <p class="text-[13px] text-muted">{t('summary', { count: report.total })}, {t('recent', { count: report.recent })}. {#if report.total > report.bans.length}{t('more', { count: report.bans.length })}{/if}</p>
        {#if report.tools.includes('fail2ban') && allowed('setBanProbes')}
          {#key [report, round]}<Checkbox label={t('block')} help={t('blockHelp')} checked={report.probes} disabled={saving} onchange={block} />{/key}
        {/if}
        {#if report.bans.length}
          <Table label={t('label')} filter={t('filter')} rows={report.bans} {columns} key={(ban) => `${ban.tool} ${ban.address}`} />
        {:else}
          <EmptyState heading="h3" icon="shield" title={t('none')} text={t('noneText')} />
        {/if}
      {/if}
    {/snippet}
  </Load>
</section>
