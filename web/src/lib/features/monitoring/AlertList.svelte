<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import AskButton from '#lib/features/assistant/AskButton.svelte';
  import { duration } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Section from '#lib/ui/Section.svelte';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';
  import AlertAction from './AlertAction.svelte';
  import AlertItem from './AlertItem.svelte';
  import AlertRead from './AlertRead.svelte';
  import MuteButton from './MuteButton.svelte';
  import MuteNotice from './MuteNotice.svelte';
  import { alertsOptions, markRead, type Alert } from './alerts.ts';

  const t = messages('monitoring.alerts', {
    open: 'Open alerts', past: 'Past alerts', filter: 'Filter past alerts', severity: 'Severity', what: 'Alert', opened: 'Opened', lasted: 'Lasted',
    calm: 'No open alerts', calmText: 'Full disks, stopped services, failing certificates and backups show up here.', channels: 'Notification channels', readAll: 'Mark all as read', none: 'No past alerts', ask: 'What does this alert mean and how do I solve it? {alert}',
  });
  const RANK = ['info', 'warning', 'critical'];
  const query = createQuery(() => alertsOptions(false));
  const columns: Column<Alert>[] = [
    { key: 'title', label: t('what'), value: (a) => `${a.title} ${a.detail}`, cell: what },
    { key: 'severity', label: t('severity'), value: (a) => RANK.indexOf(a.severity), cell: severity, from: 'sm' },
    { key: 'opened', label: t('opened'), value: (a) => a.opened_at, cell: opened },
    { key: 'lasted', label: t('lasted'), value: (a) => a.resolved_at - a.opened_at, cell: lasted, num: true, from: 'md' },
  ];
  const urgent = (alerts: Alert[]) => alerts.filter((a) => !a.resolved_at).sort((a, b) => RANK.indexOf(b.severity) - RANK.indexOf(a.severity) || b.opened_at - a.opened_at);
</script>

{#snippet severity(alert: Alert)}<State state={alert.severity} />{/snippet}
{#snippet what(alert: Alert)}<p class="font-medium">{alert.title}</p><p class="text-xs text-muted">{alert.detail}</p>{/snippet}
{#snippet opened(alert: Alert)}<Time at={alert.opened_at} />{/snippet}
{#snippet lasted(alert: Alert)}{duration(alert.resolved_at - alert.opened_at)}{/snippet}

<MuteNotice />
<Load {query}>
  {#snippet children(alerts)}
    {const current = $derived(urgent(alerts))}
    <Section title={t('open')}>
      {#snippet actions()}{#if current.some((alert) => !alert.read)}<button type="button" class="btn btn-sm" onclick={() => markRead(current)}><Icon name="check" />{t('readAll')}</button>{/if}<MuteButton />{#if allowed('listChannels')}<a class="link text-[13px]" href="/monitoring/channels">{t('channels')}</a>{/if}{/snippet}
      {#if current.length === 0}<EmptyState icon="circle-check" heading="h3" title={t('calm')} text={t('calmText')} />{/if}
      <ul class="space-y-2 p-2">
        {#each current as alert (alert.id)}
          <AlertItem {alert} heading="h3"><AlertAction {alert} /><AskButton subject={alert.title} question={`${t('ask', { alert: alert.title })}\n${alert.detail}`} /><AlertRead {alert} /></AlertItem>
        {/each}
      </ul>
    </Section>
    <section>
      <h2 class="mb-2 text-[15px] font-semibold">{t('past')}</h2>
      <Table label={t('past')} rows={alerts.filter((a) => a.resolved_at)} {columns} key={(a) => a.id} filter={t('filter')} sort={{ key: 'opened', down: true }}>
        {#snippet empty()}<EmptyState icon="history" heading="h3" title={t('none')} />{/snippet}
      </Table>
    </section>
  {/snippet}
</Load>
