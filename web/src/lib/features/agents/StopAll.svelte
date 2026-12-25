<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { aiSettingsOptions } from '#lib/features/assistant/queries.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed, feature } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import { agentsOptions } from './queries.ts';

  const t = messages('agents.stop', {
    all: 'Stop all AI', agents: 'Stop all agents', titleAll: 'Stop all AI?', titleAgents: 'Stop all agents?', assistantStops: 'Nobody can use the assistant until you switch it on again.',
    agentsStop: 'The tokens of all agents stop working at once and open proposals are cancelled. Afterwards each agent has to be resumed and needs a new token.', assistantStays: 'The assistant stays on, because only an owner can stop it.',
    stopped: 'All AI is stopped', agentsStopped: 'All agents are stopped', resume: 'Switch the assistant on', resumed: 'The assistant is on',
  });
  const agents = createQuery(() => ({ ...agentsOptions(), enabled: allowed('listAgents') }));
  const settings = createQuery(() => ({ ...aiSettingsOptions(), enabled: feature('assistant') }));
  const agentsRun = $derived(allowed('pauseAgents') && Boolean(agents.data?.some(({ paused }) => !paused)));
  const assistantRuns = $derived(Boolean(settings.data?.enabled));
  const mayAssistant = $derived(feature('assistant') && allowed('updateAiSettings'));
  /** Everything that runs is stopped, or only the agents, for somebody who may not switch the assistant. */
  const all = $derived(mayAssistant || !assistantRuns);
  /** Agents are resumed one by one, because one may have been paused for a reason. */
  const resumable = $derived(mayAssistant && !agentsRun && settings.data && !assistantRuns && settings.data.key_set && settings.data.consent);
  let busy = $state(false);

  const refresh = () => Promise.all([keys.agents.all, keys.changeSets.all, keys.ai.settings].map((queryKey) => queryClient.invalidateQueries({ queryKey })));
  const switchAssistant = async (enabled: boolean) => ok(api.PUT('/ai/settings', { body: { ...settings.data!, enabled } }));

  async function act(work: () => Promise<unknown>, done: string) {
    busy = true;
    if (await attempt(work)) toast(done, { type: 'success' });
    await refresh(); // also when only the first half worked
    busy = false;
  }
  async function stop() {
    const body = [agentsRun && t('agentsStop'), assistantRuns && t(mayAssistant ? 'assistantStops' : 'assistantStays')].filter(Boolean).join(' ');
    if (!(await confirmAction({ title: t(all ? 'titleAll' : 'titleAgents'), body, action: t(all ? 'all' : 'agents'), danger: true }))) return;
    await act(async () => {
      if (agentsRun) await ok(api.POST('/agents/pause'));
      if (assistantRuns && mayAssistant) await switchAssistant(false);
    }, t(all ? 'stopped' : 'agentsStopped'));
  }
</script>

{#if agentsRun || (assistantRuns && mayAssistant)}
  <button type="button" class="btn btn-sm btn-danger" disabled={busy} onclick={stop}><Icon name="pause" />{t(all ? 'all' : 'agents')}</button>
{:else if resumable}
  <button type="button" class="btn btn-sm" disabled={busy} onclick={() => act(() => switchAssistant(true), t('resumed'))}><Icon name="play" />{t('resume')}</button>
{/if}
