<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { untrack } from 'svelte';
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import State from '#lib/ui/State.svelte';
  import SubTabs from '#lib/ui/SubTabs.svelte';
  import BanList from './BanList.svelte';
  import BlockList from './BlockList.svelte';
  import RuleDialog from './RuleDialog.svelte';
  import RuleTable from './RuleTable.svelte';
  import type { Rule } from './rules.ts';
  import { applyRules, resumeTrial, trial } from './trial.svelte.ts';
  import TrialCountdown from './TrialCountdown.svelte';

  const t = messages('firewall.page', {
    active: 'The firewall is on', off: 'The firewall is off', activeText: 'Everything is closed except SSH, the web ports 80 and 443, LDB on 844 and the rules below. Blocked countries, networks and addresses are refused before that.', offText: 'Every service on this server that listens on a public address can be reached.',
    changed: 'Your changes are not active yet.', apply: 'Apply changes', turnOn: 'Switch on the firewall', applyText: 'You then have 60 seconds to confirm that everything still works. Without that, the previous rules come back.',
    add: 'Open a port', warnings: 'Please note', ruleset: 'Show the loaded nftables rules', trying: 'On trial', tabs: 'Parts of the firewall', rules: 'Rules', blocks: 'Countries and networks', bans: 'Blocked addresses',
  });
  const query = createQuery(() => ({ queryKey: keys.firewall, queryFn: () => ok(api.GET('/firewall')) }));
  let editing = $state.raw<{ rule?: Rule }>();
  $effect(() => {
    const firewall = query.data;
    if (firewall) untrack(() => resumeTrial(firewall));
  });
  const form = new Form(() => applyRules());
</script>

<Load {query} rows={6}>
  {#snippet children(firewall)}
    <TrialCountdown />
    <section class="card" aria-labelledby="firewall-state">
      <div class="flex items-start gap-3 px-4 py-3">
        <Icon name="flame" class="mt-0.5 {firewall.active ? 'text-success' : 'text-warning'}" />
        <div class="min-w-0 flex-1">
          <div class="flex flex-wrap items-center gap-2">
            <h2 id="firewall-state" class="text-[15px] font-semibold">{firewall.active ? t('active') : t('off')}</h2>
            {#if trial.running}<State state="pending" label={t('trying')} />{/if}
          </div>
          <p class="max-w-prose text-[13px] text-muted">{firewall.active ? t('activeText') : t('offText')}</p>
        </div>
      </div>
      {#if allowed('applyFirewall') && firewall.changed && !trial.running}
        <form class="flex flex-wrap items-center gap-x-4 gap-y-2 border-t border-border bg-surface-2 px-4 py-3" onsubmit={form.submit}>
          <div class="min-w-0 flex-1 basis-64 text-[13px]">
            {#if firewall.active}<p class="font-medium">{t('changed')}</p>{/if}
            <p class="text-muted">{t('applyText')}</p>
          </div>
          <button type="submit" class="btn btn-primary" aria-busy={form.busy}>{#if form.busy}<Icon name="loader" class="spin" />{/if}{firewall.active ? t('apply') : t('turnOn')}</button>
        </form>
      {/if}
    </section>
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    {#if firewall.warnings?.length}
      <Notice type="warning">
        <h2 class="font-medium">{t('warnings')}</h2>
        <ul class="list-disc ps-4">{#each firewall.warnings as warning (warning)}<li>{warning}</li>{/each}</ul>
      </Notice>
    {/if}
  {/snippet}
</Load>
<SubTabs label={t('tabs')} items={(['rules', 'blocks', 'bans'] as const).filter((id) => id === 'rules' || allowed(id === 'blocks' ? 'getBlocks' : 'listBans')).map((id) => ({ id, label: t(id) }))}>
  {#snippet children(tab)}
    {#if tab === 'blocks'}<BlockList />
    {:else if tab === 'bans'}<BanList />
    {:else if query.data}
      {const firewall = $derived(query.data)}
      {#if allowed('createFirewallRule')}
        <div class="-mb-2 flex justify-end"><button type="button" class="btn btn-sm" onclick={() => (editing = {})}><Icon name="plus" />{t('add')}</button></div>
      {/if}
      <RuleTable rules={firewall.rules} onedit={(rule) => (editing = { rule })} />
      {#if firewall.ruleset}
        <Section title={t('ruleset')} folded>
          <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
          <pre class="max-h-96 overflow-auto p-3 text-xs focus-visible:-outline-offset-2" tabindex="0" role="region" aria-label={t('ruleset')}>{firewall.ruleset}</pre>
        </Section>
      {/if}
    {/if}
  {/snippet}
</SubTabs>
{#if editing}<RuleDialog rule={editing.rule} onclose={() => (editing = undefined)} />{/if}
