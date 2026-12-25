<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Menu from '#lib/ui/Menu.svelte';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import { knownService, portsText, type Rule } from './rules.ts';

  const t = messages('firewall.table', {
    label: 'Firewall rules', filter: 'Filter rules', what: 'What', port: 'Port', who: 'Who may connect', limit: 'Limit', state: 'State', actions: 'Actions', more: 'Actions for {name}', unnamed: 'No description',
    everyone: 'Everyone', others: 'and one more|and {count} more', perMinute: 'one new connection a minute per address|{count} new connections a minute per address', noLimit: 'No limit', on: 'On', off: 'Off', stack: 'Belongs to the stack {stack}.', change: 'Change it there.',
    edit: 'Change', switchOn: 'Switch on', switchOff: 'Switch off', remove: 'Delete', removeTitle: 'Delete the rule for {port}?', removeBody: 'The port closes when you apply the changes.', removeAction: 'Delete rule',
    none: 'No rules yet', noneText: 'Only SSH and the web ports are open. Add a rule for every other service that should be reachable.',
  });
  let { rules, onedit }: { rules: Rule[]; onedit: (rule: Rule) => void } = $props();

  const title = (rule: Rule) => rule.comment || (rule.stack ? rule.stack : (knownService(rule) ?? t('unnamed')));
  const refresh = () => queryClient.invalidateQueries({ queryKey: keys.firewall });
  const toggle = ({ id, stack: _, stack_id: __, ...rule }: Rule) =>
    attempt(async () => {
      await ok(api.PUT('/firewall/rules/{id}', { params: { path: { id } }, body: { ...rule, enabled: !rule.enabled } }));
      await refresh();
    });
  async function remove(rule: Rule) {
    if (!(await confirmAction({ title: t('removeTitle', { port: portsText(rule) }), body: t('removeBody'), action: t('removeAction'), danger: true }))) return;
    await attempt(async () => {
      await ok(api.DELETE('/firewall/rules/{id}', { params: { path: { id: rule.id } } }));
      await refresh();
    });
  }
  const columns = $derived<Column<Rule>[]>([
    { key: 'what', label: t('what'), value: title, cell: what },
    { key: 'port', label: t('port'), value: (rule) => rule.port, cell: port },
    { key: 'who', label: t('who'), value: (rule) => rule.sources.join(' ') || t('everyone'), cell: who, from: 'sm' },
    { key: 'limit', label: t('limit'), value: (rule) => rule.rate_per_minute, cell: limit, from: 'lg' },
    { key: 'state', label: t('state'), value: (rule) => rule.enabled, cell: state, from: 'sm' },
    ...(allowed('updateFirewallRule') ? [{ key: 'actions', label: t('actions'), quiet: true, num: true, cell: actions }] : []),
  ]);
</script>

{#snippet sources(rule: Rule)}{rule.sources.length ? rule.sources.slice(0, 2).join(', ') : t('everyone')}{#if rule.sources.length > 2}{' '}{t('others', { count: rule.sources.length - 2 })}{/if}{/snippet}
{#snippet what(rule: Rule)}
  <span class="font-medium break-words">{title(rule)}</span>
  {#if rule.stack}<span class="flex items-start gap-1 text-xs text-muted"><Icon name="container" class="mt-px size-3.5" /><span>{t('stack', { stack: rule.stack })} {#if rule.stack_id}<a class="link" href="/docker/{rule.stack_id}?tab=settings">{t('change')}</a>{/if}</span></span>{/if}
  <span class="block text-xs text-muted sm:hidden">{@render sources(rule)}{#if !rule.enabled}, {t('off')}{/if}</span>
{/snippet}
{#snippet port(rule: Rule)}<span class="font-mono text-xs whitespace-nowrap">{portsText(rule)}</span>{/snippet}
{#snippet who(rule: Rule)}<span class="break-words">{@render sources(rule)}</span>{/snippet}
{#snippet limit(rule: Rule)}{rule.rate_per_minute ? t('perMinute', { count: rule.rate_per_minute }) : t('noLimit')}{/snippet}
{#snippet state(rule: Rule)}<State state={rule.enabled ? 'enabled' : 'disabled'} label={rule.enabled ? t('on') : t('off')} />{/snippet}
{#snippet actions(rule: Rule)}
  {#if !rule.stack}
    <Menu label={t('more', { name: `${title(rule)}, ${portsText(rule)}` })} items={[
      { label: t('edit'), icon: 'pencil', run: () => onedit(rule) },
      { label: rule.enabled ? t('switchOff') : t('switchOn'), icon: 'power', run: () => void toggle(rule) },
      { label: t('remove'), icon: 'trash', danger: true, separated: true, run: () => void remove(rule) },
    ]} />
  {/if}
{/snippet}

<Table label={t('label')} rows={rules} {columns} key={(rule) => rule.id} filter={rules.length > 8 ? t('filter') : undefined} sort={{ key: 'port', down: false }}>
  {#snippet empty()}<EmptyState icon="flame" title={t('none')} text={t('noneText')} />{/snippet}
</Table>
