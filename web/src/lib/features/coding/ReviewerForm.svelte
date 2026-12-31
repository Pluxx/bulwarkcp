<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import PasswordField from '#lib/ui/PasswordField.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextArea from '#lib/ui/TextArea.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { firstChoice, keepsKey, modelName, providerName, recipientOf } from './review.ts';

  const t = messages('coding.reviewerForm', {
    titleOn: 'Switch on the reviewer', titleChange: 'Change the reviewer', agent: 'Agent', others: 'Not installed: {names}.', install: 'Install more', untested: 'This version of {name} is newer than the one whose limits were tested.', provider: 'Provider',
    model: 'Model', modelHelp: 'Suggested: {names}. You can enter any other model of {company}.', modelExact: 'The exact name, as {company} lists it.', modelsAt: 'Names of the models: {site}', noModel: 'Enter the name of the model.', haiku: 'Haiku: quick and cheap', sonnet: 'Sonnet: recommended', opus: 'Opus: thorough and expensive',
    keyFrom: 'API key from {company}', keyHelp: 'Billed by use, apart from a subscription. It is not shown again.', keyKeep: 'Leave empty to keep it. Billed by use, apart from a subscription.', keyNew: 'The stored key isn’t handed on, so {company} needs a key of its own. Billed by use, apart from a subscription.', keyAt: 'Create a key at {site}', newTab: '(opens in a new tab)', noKey: 'Enter the API key.',
    leaves: 'What leaves the server', leavesTo: 'A copy of the project and its changes goes to {company}.', passesOn: '{company} passes it on to the maker of the model.', stays: 'Files with passwords (.env), keys and everything Git ignores stay here. A password written into ordinary code goes along.',
    more: 'More settings', minutes: 'Longest time in minutes', budget: 'Most money for each check, in dollars', budgetBy: '{name} estimates the cost, so the bill can differ.', noBudget: '{name} can’t stop at an amount of money. Only the time and the number of checks limit it. You can set a limit for money at {company}.', daily: 'Most checks a day', focus: 'What it looks for', reset: 'Back to the default',
    range: 'Enter a whole number from {min} to {max}.', noFocus: 'Say what it should look for.', on: 'Switch on', save: 'Save', cancel: 'Cancel',
  });
  /** As in the API. */
  const RANGES = { minutes: [1, 30], budget_usd: [1, 20], daily: [1, 100] } as const;
  type Limit = keyof typeof RANGES;
  const LIMITS = Object.keys(RANGES) as Limit[];
  const CLAUDE_MODELS = ['haiku', 'sonnet', 'opus'] as const;
  type Choice = Schemas['ReviewerChoice'];
  /** Opened only while a tool is installed. */
  let { workspace, reviewer, onsaved, onclose }: { workspace: number; reviewer: Schemas['Reviewer']; onsaved: () => Promise<unknown>; onclose: () => void } = $props();
  const id = $props.id();
  // The dialog lives as long as its question.
  // svelte-ignore state_referenced_locally
  const stored = reviewer;
  const { enabled, default_focus } = stored;
  const installed = stored.tools.filter((choice) => choice.installed);
  const missing = stored.tools.filter((choice) => !choice.installed).map(({ name }) => name).join(', ');
  const start = firstChoice(stored)!;
  const providerOf = ({ tool, providers }: Choice) => (enabled && tool === stored.tool && providers.includes(stored.provider) ? stored.provider : (providers[0] ?? ''));
  const modelOf = ({ tool, models }: Choice, provider: Choice['providers'][number]) => (keepsKey(stored, tool, provider) ? stored.model : (models[0] ?? ''));
  let draft = $state({
    tool: start.tool, provider: providerOf(start), model: modelOf(start, providerOf(start)), key: '', focus: stored.focus || default_focus,
    /** Null while a field is empty. */
    limits: { minutes: stored.minutes || 10, budget_usd: stored.budget_usd || 2, daily: stored.daily || 20 } as Record<Limit, number | null>,
  });
  const choice = $derived(installed.find(({ tool }) => tool === draft.tool)!);
  const company = $derived(recipientOf(choice, draft.provider));
  const keeps = $derived(keepsKey(stored, draft.tool, draft.provider));
  const limits = $derived(LIMITS.filter((name) => name !== 'budget_usd' || choice.budget));
  const claudeModels = [...new Set<string>([...CLAUDE_MODELS, ...(enabled && stored.tool === 'claude-code' ? [stored.model] : [])])];
  const claudeLabel = (model: string) => CLAUDE_MODELS.some((name) => name === model) ? t(model as (typeof CLAUDE_MODELS)[number]) : modelName(model);

  /** Another company: neither the key nor the name of the model fits any more. */
  function restart(provider: Choice['providers'][number]) {
    Object.assign(draft, { provider, model: modelOf(choice, provider), key: '' });
    form.clear();
  }
  const rangeProblem = (name: Limit) => {
    const [min, max] = RANGES[name];
    const value = draft.limits[name];
    return (value === null || !Number.isInteger(value) || value < min || value > max) && t('range', { min, max });
  };

  const form = new Form(async () => {
    const { tool, provider, focus } = draft;
    const [model, key] = [draft.model.trim(), draft.key.trim()];
    if (!form.check({ model: !model && t('noModel'), key: !keeps && !key && t('noKey'), focus: !focus.trim() && t('noFocus'), ...Object.fromEntries(limits.map((name) => [name, rangeProblem(name)])) })) return;
    // The API wants an amount also from a tool that can't stop at one.
    const amounts = { ...(draft.limits as Record<Limit, number>), ...(!choice.budget && { budget_usd: stored.budget_usd || 2 }) };
    await ok(api.PUT('/coding/workspaces/{id}/reviewer', { params: { path: { id: workspace } }, body: { tool, provider, model, focus: focus.trim(), ...amounts, ...(key && { key }) } }));
    await onsaved();
    onclose();
  }, ['tool', 'provider', 'model', 'key', 'focus', ...LIMITS]);
  const hidden = $derived(['focus', ...limits].some((name) => form.field(name)));
</script>

{#snippet limit(name: Limit, label: string, help?: string)}
  <TextField {label} {help} type="number" step="1" min={RANGES[name][0]} max={RANGES[name][1]} inputmode="numeric" required bind:value={draft.limits[name]} error={form.field(name)} />
{/snippet}

{#snippet outside(site: string, label: string)}
  <p class="help"><a class="link [overflow-wrap:anywhere]" href="https://{site}" target="_blank" rel="noopener noreferrer">{label} <span class="sr-only">{t('newTab')}</span></a></p>
{/snippet}

<Dialog title={t(enabled ? 'titleChange' : 'titleOn')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <div>
      <Select label={t('agent')} bind:value={draft.tool} onchange={() => restart(providerOf(choice))} options={installed.map(({ tool, name }) => ({ value: tool, label: name }))} error={form.field('tool')} />
      {#if missing}<p class="help">{t('others', { names: missing })} <a class="link" href="/coding/settings">{t('install')}</a></p>{/if}
      {#if choice.untested}<p class="help">{t('untested', { name: choice.name })}</p>{/if}
    </div>
    {#if choice.providers.length}
      <Select label={t('provider')} bind:value={draft.provider} onchange={() => restart(draft.provider)} options={choice.providers.map((value) => ({ value, label: providerName(value) }))} error={form.field('provider')} />
    {/if}
    {#if draft.tool === 'claude-code'}
      <Select label={t('model')} bind:value={draft.model} options={claudeModels.map((value) => ({ value, label: claudeLabel(value) }))} error={form.field('model')} />
    {:else}
      <div>
        <TextField label={t('model')} help={choice.models.length ? t('modelHelp', { names: choice.models.join(', '), company: company.name }) : t('modelExact', { company: company.name })} list="{id}-models" maxlength={100} autocomplete="off" autocapitalize="off" spellcheck="false" required bind:value={draft.model} error={form.field('model')} />
        <datalist id="{id}-models">{#each choice.models as name (name)}<option value={name}></option>{/each}</datalist>
        {#if !choice.models.length}{@render outside(company.models, t('modelsAt', { site: company.models }))}{/if}
      </div>
    {/if}
    <div>
      <PasswordField label={t('keyFrom', { company: company.name })} name="reviewer-key" help={keeps ? t('keyKeep') : enabled ? t('keyNew', { company: company.name }) : t('keyHelp')} bind:value={draft.key} autocomplete="off" required={!keeps} error={form.field('key')} />
      {@render outside(company.keys, t('keyAt', { site: company.keys }))}
    </div>
    <Notice type="info">
      <p class="font-medium">{t('leaves')}</p>
      <p>{t('leavesTo', { company: company.name })}</p>
      {#if company.passes}<p>{t('passesOn', { company: company.name })}</p>{/if}
      <p>{t('stays')}</p>
    </Notice>
    {#if !choice.budget}<p class="text-[13px] text-muted">{t('noBudget', { name: choice.name, company: company.name })}</p>{/if}
    <Section title={t('more')} folded reveal={hidden}>
      <div class="grid gap-4 p-4">
        <div class="grid items-start gap-4 sm:grid-cols-2">{@render limit('minutes', t('minutes'))}{@render limit('daily', t('daily'))}</div>
        {#if choice.budget}{@render limit('budget_usd', t('budget'), t('budgetBy', { name: choice.name }))}{/if}
        <TextArea label={t('focus')} rows={4} maxlength={2000} required bind:value={draft.focus} error={form.field('focus')} />
        <div><button type="button" class="btn btn-sm" onclick={() => (draft.focus = default_focus)}>{t('reset')}</button></div>
      </div>
    </Section>
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t(enabled ? 'save' : 'on')} busy={form.busy} />
  {/snippet}
</Dialog>
