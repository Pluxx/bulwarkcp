<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { page } from '$app/state';
  import { api, ApiError, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { messages } from '#lib/i18n/index.ts';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Select from '#lib/ui/Select.svelte';
  import AgentForm from './AgentForm.svelte';
  import { readPolicy } from './policy.ts';
  import PolicySummary from './PolicySummary.svelte';
  import { agentsOptions } from './queries.ts';

  const t = messages('agents.connectApp', {
    asks: '{app} wants to work on this server', unchecked: 'The app chose this name itself. Nobody has checked it.', from: 'Described at', returns: 'Goes back to', local: 'a program on your computer', only: 'Allow it only if you started this yourself in the app just now.',
    agent: 'Work as this agent', agentHelp: 'The rules of the agent decide what the app may do.', choose: 'Choose an agent', none: 'No agent can be used yet. Add one and choose what it may do.', add: 'Add agent', replaces: 'This agent is in use. Its token or connected app stops working at once.', allow: 'Allow', cancel: 'Cancel', leaving: 'Going back to the app…',
    broken: 'This request to connect can’t be used', cancelled: 'Nothing was connected. You can close this page.',
  });
  const asked = (name: string) => page.url.searchParams.get(name) ?? '';
  const request = $derived({ client_id: asked('client_id'), redirect_uri: asked('redirect_uri'), code_challenge: asked('code_challenge'), state: asked('state'), resource: asked('resource') });
  /** What the server doesn't see, because it is fixed for this panel. */
  const known = $derived(asked('response_type') === 'code' && asked('code_challenge_method') === 'S256');
  const app = createQuery(() => ({ queryKey: ['agents', 'connect', request], queryFn: () => ok(api.POST('/agents/connect/check', { body: request })), retry: false, enabled: known, staleTime: Infinity }));
  const agents = createQuery(agentsOptions);
  const usable = $derived((agents.data ?? []).filter((agent) => !agent.paused));
  let picked = $state<number>();
  // Only the first choice is made for people: when that agent goes away, no other one takes its place unasked.
  $effect(() => {
    picked ??= usable[0]?.id;
  });
  const chosen = $derived(usable.find(({ id }) => id === picked));
  let adding = $state(false);
  let working = $state(false);
  let step = $state<'asking' | 'leaving' | 'cancelled'>('asking');

  async function allow() {
    if (!chosen) return;
    working = true;
    await attempt(async () => {
      const { redirect } = await ok(api.POST('/agents/{id}/connect', { params: { path: { id: chosen.id } }, body: request }));
      step = 'leaving';
      location.assign(redirect);
    });
    working = false;
  }
</script>

<div class="card grid max-w-xl gap-4 p-5">
  {#if !known || app.isError}
    <ErrorState error={app.error ?? new ApiError(400, 'invalid', t('broken'))} />
  {:else if step === 'cancelled'}<p role="status">{t('cancelled')}</p>
  {:else if step === 'leaving'}<p role="status">{t('leaving')}</p>
  {:else}
    <Load query={app} rows={4}>
      {#snippet children(one)}
        <div>
          <h2 class="text-[15px] font-semibold break-words">{t('asks', { app: one.name })}</h2>
          <p class="mt-1 text-[13px] text-muted">{t('unchecked')}</p>
        </div>
        <dl class="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-[13px]">
          <dt class="text-muted">{t('from')}</dt><dd class="font-medium break-all">{one.host}</dd>
          <dt class="text-muted">{t('returns')}</dt><dd class="font-medium break-all">{one.returns_to}{#if one.local}{' '}({t('local')}){/if}</dd>
        </dl>
        <Notice type="warning">{t('only')}</Notice>
        <Load query={agents} rows={2}>
          {#snippet children()}
            {#if usable.length}
              <div>
                <Select label={t('agent')} help={t('agentHelp')} options={[...(chosen ? [] : [{ value: 0, label: t('choose'), disabled: true }]), ...usable.map(({ id, name }) => ({ value: id, label: name }))]} bind:value={() => chosen?.id ?? 0, (id) => (picked = id)} />
                {#if chosen}<div class="mt-2"><PolicySummary policy={readPolicy(chosen.policy)} /></div>{/if}
              </div>
              {#if chosen?.has_token}<Notice>{t('replaces')}</Notice>{/if}
            {:else}<p class="text-[13px]">{t('none')}</p>{/if}
            <div class="flex flex-wrap gap-2">
              {#if chosen}<button type="button" class="btn btn-primary" disabled={working} onclick={allow}>{t('allow')}</button>{/if}
              <button type="button" class="btn" disabled={working} onclick={() => (step = 'cancelled')}>{t('cancel')}</button>
              <button type="button" class="btn btn-ghost ms-auto" onclick={() => (adding = true)}>{t('add')}</button>
            </div>
          {/snippet}
        </Load>
      {/snippet}
    </Load>
  {/if}
</div>
{#if adding}<AgentForm agent={undefined} onclose={() => (adding = false)} oncreated={(id) => (picked = id)} />{/if}
