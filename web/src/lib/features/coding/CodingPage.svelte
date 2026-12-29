<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import FeatureGate from '#lib/features/settings/FeatureGate.svelte';
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed, feature } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import CreateWorkspace from './CreateWorkspace.svelte';
  import { awake, codingOptions } from './queries.ts';
  import ToolList from './ToolList.svelte';
  import WorkspaceList from './WorkspaceList.svelte';

  const t = messages('coding', {
    title: 'Agents', create: 'Create workspace', small: 'This server has less than 2 GB of memory. Coding agents need more, so no console starts here.',
    room: '{awake} of at most {most} consoles are awake. Each may use up to {each} of memory, and {free} are available.',
  });
  const query = createQuery(() => ({ ...codingOptions(), enabled: allowed('getCoding') }));
  let creating = $state(false);
</script>

<PageHeader title={t('title')}>
  {#snippet actions()}{#if allowed('createWorkspace')}<button type="button" class="btn btn-sm btn-primary" onclick={() => (creating = true)}><Icon name="plus" />{t('create')}</button>{/if}{/snippet}
</PageHeader>
<Page>
  {#if allowed('getCoding')}
    <Load {query}>
      {#snippet children({ tools, workspaces, enough_memory, available_mb, console_mb, max_awake })}
        <div class="grid gap-8">
          {#if enough_memory}<p class="text-[13px] text-muted">{t('room', { awake: awake(workspaces).length, most: max_awake, each: bytes(console_mb * 1024 ** 2), free: bytes(available_mb * 1024 ** 2) })}</p>
          {:else}<Notice type="warning">{t('small')}</Notice>{/if}
          <WorkspaceList {workspaces} oncreate={() => (creating = true)} />
          <ToolList {tools} />
        </div>
      {/snippet}
    </Load>
  {:else if !feature('coding') && allowed('setFeature')}<FeatureGate name="coding" icon="code" />{:else}<Forbidden />{/if}
</Page>
{#if creating}<CreateWorkspace onclose={() => (creating = false)} />{/if}
