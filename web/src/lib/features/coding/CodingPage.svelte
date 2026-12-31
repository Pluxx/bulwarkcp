<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import FeatureGate from '#lib/features/settings/FeatureGate.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed, feature } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import CodingTabs from './CodingTabs.svelte';
  import CreateWorkspace from './CreateWorkspace.svelte';
  import { awake, codingOptions, isReady } from './queries.ts';
  import RunningConsoles from './RunningConsoles.svelte';
  import WorkspaceList from './WorkspaceList.svelte';

  const t = messages('coding', {
    title: 'Agents', create: 'Create workspace', small: 'This server has less than 2 GB of memory. Coding agents need more, so no console starts here.',
    settings: 'Programs and settings', noAgent: 'No agent is installed yet.', choose: 'Choose one',
  });
  const query = createQuery(() => ({ ...codingOptions(), enabled: allowed('getCoding'), refetchInterval: ({ state }) => (state.data && awake(state.data.workspaces).length ? 15_000 : false) }));
  let creating = $state(false);
</script>

{#snippet tabs()}<CodingTabs current="workspaces" />{/snippet}
<PageHeader title={t('title')} tabs={allowed('getStudio') ? tabs : undefined}>
  {#snippet actions()}
    {#if allowed('getCoding')}<a class="btn btn-sm btn-icon" href="/coding/settings" aria-label={t('settings')}><Icon name="settings" /></a>{/if}
    {#if allowed('createWorkspace')}<button type="button" class="btn btn-sm btn-primary" onclick={() => (creating = true)}><Icon name="plus" />{t('create')}</button>{/if}
  {/snippet}
</PageHeader>
<Page>
  {#if allowed('getCoding')}
    <Load {query}>
      {#snippet children({ tools, workspaces, enough_memory })}
        <div class="grid gap-6">
          {#if !enough_memory}<Notice type="warning">{t('small')}</Notice>
          {:else if !tools.some((tool) => !tool.builtin && isReady(tool))}<Notice type="info">{t('noAgent')} <a class="link" href="/coding/settings">{t('choose')}</a></Notice>{/if}
          <RunningConsoles {workspaces} {tools} />
          <WorkspaceList {workspaces} oncreate={() => (creating = true)} />
        </div>
      {/snippet}
    </Load>
  {:else if !feature('coding') && allowed('setFeature')}<FeatureGate name="coding" icon="terminal-ai" />{:else}<Forbidden />{/if}
</Page>
{#if creating}<CreateWorkspace onclose={() => (creating = false)} />{/if}
