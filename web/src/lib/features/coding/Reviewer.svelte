<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import State from '#lib/ui/State.svelte';
  import { reviewerOptions } from './queries.ts';
  import { firstChoice, modelName, providerName } from './review.ts';
  import ReviewerForm from './ReviewerForm.svelte';

  const t = messages('coding.reviewer', {
    title: 'Reviewer', text: 'A second model reads the changes of a project and names mistakes, but can’t change anything.', on: 'Switch on', change: 'Change', off: 'Switch off', agent: 'Agent', provider: 'Provider', model: 'Model', checks: 'Checks', used: '{used} of {daily} today',
    missingTool: 'The reviewer needs {name}, which isn’t installed.', noTool: 'The reviewer needs a coding agent, and none is installed yet.', install: 'Install it', installOne: 'Install one', offTitle: 'Switch off the reviewer?', offText: 'Its API key, its settings and its answers are deleted. To switch it on again you need a key.',
  });
  let { workspace }: { workspace: number } = $props();
  // Read anew each time, because tools come and go on another page.
  const query = createQuery(() => ({ ...reviewerOptions(workspace), staleTime: 0 }));
  let editing = $state(false);
  let setUp = $state<HTMLButtonElement>();
  async function switchOff() {
    if (!(await confirmAction({ title: t('offTitle'), body: t('offText'), action: t('off'), danger: true }))) return;
    if (!(await attempt(() => ok(api.DELETE('/coding/workspaces/{id}/reviewer', { params: { path: { id: workspace } } }))))) return;
    setUp?.focus(); // the button that was used goes away
    await query.refetch();
  }
</script>

<Section title={t('title')} text={t('text')}>
  {#snippet actions()}{#if query.data?.enabled}<State state="enabled" />{/if}{/snippet}
  <Load {query} rows={2}>
    {#snippet children(reviewer)}
      {const used = $derived(reviewer.tools.find(({ tool }) => tool === reviewer.tool))}
      {const possible = $derived(firstChoice(reviewer) !== undefined)}
      <div class="grid gap-3 px-4 py-3">
        {#if reviewer.enabled && !used?.installed}<Notice type="warning">{t('missingTool', { name: used?.name ?? reviewer.tool })} <a class="link" href="/coding/settings">{t('install')}</a></Notice>
        {:else if !possible}<Notice type="info">{t('noTool')} <a class="link" href="/coding/settings">{t('installOne')}</a></Notice>{/if}
        {#if reviewer.enabled}
          <dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-6 gap-y-1 text-[13px]">
            <dt class="text-muted">{t('agent')}</dt><dd>{used?.name ?? reviewer.tool}</dd>
            {#if reviewer.provider}<dt class="text-muted">{t('provider')}</dt><dd>{providerName(reviewer.provider)}</dd>{/if}
            <dt class="text-muted">{t('model')}</dt><dd class="[overflow-wrap:anywhere]">{modelName(reviewer.model)}</dd>
            <dt class="text-muted">{t('checks')}</dt><dd class="tabular-nums">{t('used', { used: reviewer.used_today, daily: reviewer.daily })}</dd>
          </dl>
        {/if}
        {#if reviewer.enabled || possible}
          <div class="flex flex-wrap gap-2">
            {#if possible}<button type="button" class="btn btn-sm" bind:this={setUp} onclick={() => (editing = true)}>{t(reviewer.enabled ? 'change' : 'on')}</button>{/if}
            {#if reviewer.enabled}<button type="button" class="btn btn-sm" onclick={switchOff}>{t('off')}</button>{/if}
          </div>
        {/if}
      </div>
    {/snippet}
  </Load>
</Section>
{#if editing && query.data}<ReviewerForm {workspace} reviewer={query.data} onsaved={() => query.refetch()} onclose={() => (editing = false)} />{/if}
