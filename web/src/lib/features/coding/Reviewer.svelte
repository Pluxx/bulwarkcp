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
  import { codingOptions, isReady, reviewerOptions } from './queries.ts';
  import { modelName } from './review.ts';
  import ReviewerForm from './ReviewerForm.svelte';

  const t = messages('coding.reviewer', {
    title: 'Reviewer', text: 'A second model reads the changes of a project and names mistakes, but can’t change anything.', on: 'Switch on', change: 'Change', off: 'Switch off', model: 'Model', checks: 'Checks', used: '{used} of {daily} today',
    missing: 'The reviewer needs Claude Code, which isn’t installed.', install: 'Install it', offTitle: 'Switch off the reviewer?', offText: 'Its API key, its settings and its answers are deleted. To switch it on again you need a key.',
  });
  let { workspace }: { workspace: number } = $props();
  const query = createQuery(() => reviewerOptions(workspace));
  const coding = createQuery(() => codingOptions());
  const missing = $derived(coding.data !== undefined && !coding.data.tools.some((tool) => tool.id === 'claude-code' && isReady(tool)));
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
      <div class="grid gap-3 px-4 py-3">
        {#if missing}<Notice type={reviewer.enabled ? 'warning' : 'info'}>{t('missing')} <a class="link" href="/coding/settings">{t('install')}</a></Notice>{/if}
        {#if reviewer.enabled}
          <dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-6 gap-y-1 text-[13px]">
            <dt class="text-muted">{t('model')}</dt><dd>{modelName(reviewer.model)}</dd>
            <dt class="text-muted">{t('checks')}</dt><dd class="tabular-nums">{t('used', { used: reviewer.used_today, daily: reviewer.daily })}</dd>
          </dl>
        {/if}
        {#if reviewer.enabled || !missing}
          <div class="flex flex-wrap gap-2">
            <button type="button" class="btn btn-sm" bind:this={setUp} onclick={() => (editing = true)}>{t(reviewer.enabled ? 'change' : 'on')}</button>
            {#if reviewer.enabled}<button type="button" class="btn btn-sm" onclick={switchOff}>{t('off')}</button>{/if}
          </div>
        {/if}
      </div>
    {/snippet}
  </Load>
</Section>
{#if editing && query.data}<ReviewerForm {workspace} reviewer={query.data} onsaved={() => query.refetch()} onclose={() => (editing = false)} />{/if}
