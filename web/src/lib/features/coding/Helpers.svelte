<script lang="ts">
  import { tick } from 'svelte';
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import State from '#lib/ui/State.svelte';
  import HelperForm from './HelperForm.svelte';
  import HelperNotes from './HelperNotes.svelte';
  import { MOST_HELPERS, proposedTools, type Helper } from './helpers.ts';
  import HelpersOn from './HelpersOn.svelte';
  import { codingOptions, helpersOptions, toolName, type Tool } from './queries.ts';

  const t = messages('coding.helpers', {
    title: 'Agents may ask each other', text: 'While one agent works, it asks another one for a check or a second opinion, by itself and as you arrange it here.',
    setUp: 'Set up helpers', off: 'Switch off', add: 'Add a helper', change: 'Change', changeName: 'Change {name}', remove: 'Remove {name}', list: 'Helpers', full: 'More than 8 helpers aren’t possible.', gone: 'not installed',
    missing: 'No agent is installed that could be asked.', install: 'Install one',
    offTitle: 'Switch off asking each other?', offText: 'The list of helpers is deleted. Agents that are open now may still try to ask until they start again.', removeTitle: 'Remove the helper {name}?', removeText: 'Agents that are open now may still try to ask it until they start again.', removeAction: 'Remove',
  });
  let { workspace }: { workspace: number } = $props();
  const query = createQuery(() => helpersOptions(workspace));
  const coding = createQuery(() => codingOptions());
  const helpers = $derived(query.data?.helpers ?? []);
  const installed = $derived(query.data?.tools as Helper['tool'][] | undefined ?? []);
  /** Not every installed agent can be asked: the server names those that can. */
  const askable = (tools: Tool[], old?: Helper) => tools.filter(({ id }) => id === old?.tool || installed.some((one) => one === id));
  const used = $derived(coding.data?.workspaces.find(({ id }) => id === workspace)?.consoles.map(({ tool }) => tool) ?? []);
  const proposed = $derived(proposedTools(installed, used));
  /** Decided when it opens. */
  let open = $state.raw<{ old?: Helper }>();
  /** One button for both, so that the focus stays on it. */
  let first = $state<HTMLButtonElement>();
  let last = $state<HTMLButtonElement>();

  async function save(list: Helper[]) {
    await ok(api.PUT('/coding/workspaces/{id}/helpers', { params: { path: { id: workspace } }, body: { helpers: list } }));
    await query.refetch();
  }
  const put = (helper: Helper) => save(open?.old ? helpers.map((one) => (one.name === open?.old?.name ? helper : one)) : [...helpers, helper]);
  async function close() {
    open = undefined;
    await tick();
    if (document.activeElement === document.body) (first ?? last)?.focus();
  }
  async function shrink(list: Helper[], question: { title: string; body: string; action: string }) {
    if (!(await confirmAction({ ...question, danger: true })) || !(await attempt(() => save(list)))) return;
    await tick();
    first?.focus(); // the button that was used is gone
  }
  const switchOff = () => shrink([], { title: t('offTitle'), body: t('offText'), action: t('off') });
  const remove = ({ name }: Helper) => (helpers.length === 1 ? switchOff() : shrink(helpers.filter((one) => one.name !== name), { title: t('removeTitle', { name }), body: t('removeText'), action: t('removeAction') }));
</script>

<Section title={t('title')} text={t('text')}>
  {#snippet actions()}{#if helpers.length}<State state="enabled" />{/if}{/snippet}
  <Load query={coding} rows={2}>
    {#snippet children({ tools })}
      <Load {query} rows={2}>
        {#snippet children()}
          {#if helpers.length}
            <ul class="divide-y divide-border border-y border-border" aria-label={t('list')}>
              {#each helpers as helper (helper.name)}
                <li class="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-2 text-[13px]">
                  <div class="min-w-0 flex-1 basis-48 [overflow-wrap:anywhere]">
                    <p><span class="font-mono font-medium">{helper.name}</span> <span class="text-muted">{[toolName(tools, helper.tool), helper.model, !installed.includes(helper.tool) && t('gone')].filter(Boolean).join(', ')}</span></p>
                    <p class="text-xs text-muted">{helper.when}</p>
                  </div>
                  <button type="button" class="btn btn-sm" aria-label={t('changeName', { name: helper.name })} onclick={() => (open = { old: helper })}>{t('change')}</button>
                  <button type="button" class="btn btn-sm btn-ghost btn-icon" aria-label={t('remove', { name: helper.name })} onclick={() => remove(helper)}><Icon name="trash" /></button>
                </li>
              {/each}
            </ul>
          {/if}
          <div class="grid gap-3 px-4 py-3">
            {#if !proposed}<Notice type={helpers.length ? 'warning' : 'info'}>{t('missing')} <a class="link" href="/coding/settings">{t('install')}</a></Notice>{/if}
            {#if helpers.length}<div class="text-xs text-muted"><HelperNotes /></div>{/if}
            {#if helpers.length >= MOST_HELPERS}<p class="text-xs text-muted">{t('full')}</p>{/if}
            {#if proposed || helpers.length}
              <div class="flex flex-wrap gap-2">
                {#if proposed && helpers.length < MOST_HELPERS}<button type="button" class="btn btn-sm" bind:this={first} onclick={() => (open = {})}>{t(helpers.length ? 'add' : 'setUp')}</button>{/if}
                {#if helpers.length}<button type="button" class="btn btn-sm" bind:this={last} onclick={switchOff}>{t('off')}</button>{/if}
              </div>
            {/if}
          </div>
          {#if open && (open.old || helpers.length)}
            <HelperForm old={open.old} tool={proposed?.[0] ?? open.old!.tool} others={helpers.map(({ name }) => name).filter((name) => name !== open?.old?.name)} tools={askable(tools, open.old)} save={put} onclose={close} />
          {:else if open && proposed}<HelpersOn {proposed} tools={askable(tools)} {save} onclose={close} />{/if}
        {/snippet}
      </Load>
    {/snippet}
  </Load>
</Section>
