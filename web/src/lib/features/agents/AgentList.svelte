<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { number, period } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import CopyButton from '#lib/ui/CopyButton.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Menu from '#lib/ui/Menu.svelte';
  import SecretOnce from '#lib/ui/SecretOnce.svelte';
  import Section from '#lib/ui/Section.svelte';
  import State from '#lib/ui/State.svelte';
  import AgentForm from './AgentForm.svelte';
  import { clientConfig, mcpAddress, sshConfig } from './client.ts';
  import { readPolicy } from './policy.ts';
  import PolicySummary from './PolicySummary.svelte';
  import { agentsOptions, type Agent } from './queries.ts';

  const t = messages('agents', {
    title: 'Agents', text: 'External AI agents that connect to this panel with a token.', add: 'Add agent', none: 'No agents yet', noneText: 'Add one, choose what it may do and give its token to your AI client.', meta: 'Added by {owner} · {count} calls in 24 h',
    more: 'Actions for {name}', edit: 'Change rules', token: 'Create token', tokenLabel: 'Create token for {name}', resume: 'Resume', resumeLabel: 'Resume {name}', remove: 'Delete', app: 'Connected app: {app}', disconnect: 'Disconnect', disconnectTitle: 'Disconnect {name}?', disconnectBody: 'Its token and its connected app stop working at once. The rules of the agent stay.', disconnected: 'Agent disconnected',
    resumed: '{name} may work again. It needs a new token.',
    tokenTitle: 'Create a new token for {name}?', tokenBody: 'The token it uses now stops working at once.', tokenOf: 'Token for {name}', secret: 'Token', valid: 'It works for {time} and is not shown again. Give it only to the agent.', withToken: 'Copy client settings with this token', done: 'Done',
    removeTitle: 'Delete the agent {name}?', removeBody: 'Its token stops working at once.', removeAction: 'Delete agent', removed: 'Agent deleted',
    connect: 'Connect a client', connectText: 'Three ways for apps that speak MCP. The agent decides what the app may do.', address: 'Sign in with the browser', addressHelp: 'Give the app this address. It opens a page of this panel, where you choose the agent. The app must be able to reach the panel.', ssh: 'Over SSH', sshNote: 'For an app on a computer that signs in to this server as root with a key. No token and no open port. Replace the name of the agent.', copySsh: 'Copy settings for SSH', sshAgent: 'name of the agent', copyAddress: 'Copy MCP address', config: 'With a token', copyConfig: 'Copy client settings', configNote: 'Most clients take this entry in their list of MCP servers. Replace <token>.',
  });
  const query = createQuery(agentsOptions);
  let editing = $state.raw<{ agent?: Agent }>();
  let issued = $state.raw<{ name: string; token: string; minutes?: number | undefined }>();
  const refresh = () => queryClient.invalidateQueries({ queryKey: keys.agents.all });

  async function issue(id: number, name: string) {
    await attempt(async () => {
      const { token } = await ok(api.POST('/agents/{id}/token', { params: { path: { id } } }));
      const policy = readPolicy(query.data?.find((agent) => agent.id === id)?.policy ?? '');
      issued = { name, token, minutes: policy?.tokenMinutes };
    });
  }
  async function renew({ id, name }: Agent) {
    if (await confirmAction({ title: t('tokenTitle', { name }), body: t('tokenBody'), action: t('token') })) await issue(id, name);
  }
  const resume = ({ id, name }: Agent) =>
    attempt(async () => {
      await ok(api.POST('/agents/{id}/resume', { params: { path: { id } } }));
      await refresh();
      toast(t('resumed', { name }), { type: 'success' });
    });
  async function disconnect({ id, name }: Agent) {
    if (!(await confirmAction({ title: t('disconnectTitle', { name }), body: t('disconnectBody'), action: t('disconnect') }))) return;
    await attempt(async () => {
      await ok(api.DELETE('/agents/{id}/token', { params: { path: { id } } }));
      await refresh();
      toast(t('disconnected'), { type: 'success' });
    });
  }
  async function remove({ id, name }: Agent) {
    if (!(await confirmAction({ title: t('removeTitle', { name }), body: t('removeBody'), action: t('removeAction'), danger: true }))) return;
    await attempt(async () => {
      await ok(api.DELETE('/agents/{id}', { params: { path: { id } } }));
      await refresh();
      toast(t('removed'), { type: 'success' });
    });
  }
</script>

{#snippet add()}{#if allowed('createAgent')}<button type="button" class="btn btn-sm btn-primary" onclick={() => (editing = {})}><Icon name="plus" />{t('add')}</button>{/if}{/snippet}

{#snippet snippetOf(title: string, config: string, copy: string, help: string)}
  <div>
    <div class="mb-1 flex items-center gap-2"><h3 class="label mb-0 flex-1">{title}</h3><CopyButton value={config} label={copy} /></div>
    <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
    <pre class="overflow-x-auto rounded-md border border-border bg-surface-2 p-3 text-xs" tabindex="0">{config}</pre>
    <p class="help">{help}</p>
  </div>
{/snippet}

<div class="grid max-w-4xl gap-4">
  <Section title={t('title')} text={t('text')}>
    {#snippet actions()}
      {#if query.data?.length}{@render add()}{/if}
    {/snippet}
    <Load {query} rows={4}>
      {#snippet children(agents)}
        {#if agents.length === 0}<EmptyState icon="bot" heading="h3" title={t('none')} text={t('noneText')}>{@render add()}</EmptyState>{/if}
        <ul class="divide-y divide-border">
          {#each agents as agent (agent.id)}
            <li class="flex flex-wrap items-start gap-x-3 gap-y-2 px-4 py-3">
              <div class="min-w-0 flex-1 basis-60">
                <h3 class="text-[13px] font-semibold break-words">{agent.name}</h3>
                <PolicySummary policy={readPolicy(agent.policy)} />
                <p class="mt-1 text-xs text-subtle">{t('meta', { owner: agent.owner, count: number(agent.calls_24h) })}</p>
                {#if agent.app}<p class="mt-1 text-xs break-words">{t('app', { app: agent.app })}</p>{/if}
                {#if agent.paused && agent.paused_reason}<p class="mt-1 text-xs text-warning">{agent.paused_reason}</p>{/if}
              </div>
              <State state={agent.paused ? 'paused' : 'active'} />
              {#if allowed('updateAgent')}
                {#if agent.paused}<button type="button" class="btn btn-sm" aria-label={t('resumeLabel', { name: agent.name })} onclick={() => resume(agent)}>{t('resume')}</button>
                {:else}<button type="button" class="btn btn-sm" aria-label={t('tokenLabel', { name: agent.name })} onclick={() => renew(agent)}>{t('token')}</button>{/if}
                <Menu
                  label={t('more', { name: agent.name })}
                  items={[{ label: t('edit'), icon: 'pencil', run: () => (editing = { agent }) }, ...(agent.has_token ? [{ label: t('disconnect'), icon: 'offline' as const, run: () => void disconnect(agent) }] : []), { label: t('remove'), icon: 'trash', danger: true, separated: true, run: () => void remove(agent) }]}
                />
              {/if}
            </li>
          {/each}
        </ul>
      {/snippet}
    </Load>
  </Section>
  <Section title={t('connect')} text={t('connectText')}>
    <div class="grid grid-cols-1 gap-4 p-4">
      <div>
        <h3 class="label">{t('address')}</h3>
        <div class="flex items-center gap-1 rounded-md border border-border bg-surface-2 ps-3 pe-1"><code class="min-w-0 flex-1 py-1.5 text-xs break-all">{mcpAddress()}</code><CopyButton value={mcpAddress()} label={t('copyAddress')} /></div>
        <p class="help">{t('addressHelp')}</p>
      </div>
      {@render snippetOf(t('ssh'), sshConfig(query.data?.[0]?.name ?? t('sshAgent')), t('copySsh'), t('sshNote'))}
      {@render snippetOf(t('config'), clientConfig(), t('copyConfig'), t('configNote'))}
    </div>
  </Section>
</div>

{#if editing}<AgentForm agent={editing.agent} onclose={() => (editing = undefined)} oncreated={issue} />{/if}
{#if issued}
  <Dialog title={t('tokenOf', { name: issued.name })} onclose={() => (issued = undefined)}>
    <SecretOnce label={t('secret')} value={issued.token} note={issued.minutes ? t('valid', { time: period(issued.minutes * 60) }) : undefined} />
    <div class="mt-3"><CopyButton value={clientConfig(issued.token)} label={t('withToken')} text /></div>
    {#snippet footer()}<button type="button" class="btn" onclick={() => (issued = undefined)}>{t('done')}</button>{/snippet}
  </Dialog>
{/if}
