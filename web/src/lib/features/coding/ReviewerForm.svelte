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

  const t = messages('coding.reviewerForm', {
    titleOn: 'Switch on the reviewer', titleChange: 'Change the reviewer', model: 'Model', haiku: 'Haiku: quick and cheap', sonnet: 'Sonnet: recommended', opus: 'Opus: thorough and expensive',
    key: 'API key', keyHelp: 'Billed by use, apart from a subscription. It is not shown again.', keyKeep: 'Leave empty to keep it. Billed by use, apart from a subscription.', keyLink: 'Create a key at console.anthropic.com', newTab: '(opens in a new tab)', noKey: 'Enter the API key.',
    leaves: 'What leaves the server', leavesText: 'A copy of the project and its changes goes to Anthropic. Files with passwords (.env), keys and everything Git ignores stay here. A password written into ordinary code goes along.',
    more: 'More settings', minutes: 'Longest time in minutes', budget: 'Most money for each check, in dollars', budgetHelp: 'Claude Code estimates the cost, so the bill can differ.', daily: 'Most checks a day', focus: 'What it looks for', reset: 'Back to the default',
    range: 'Enter a whole number from {min} to {max}.', noFocus: 'Say what it should look for.', on: 'Switch on', save: 'Save', cancel: 'Cancel',
  });
  /** As in the API. */
  const RANGES = { minutes: [1, 30], budget_usd: [1, 20], daily: [1, 100] } as const;
  type Limit = keyof typeof RANGES;
  const LIMITS = Object.keys(RANGES) as Limit[];
  let { workspace, reviewer, onsaved, onclose }: { workspace: number; reviewer: Schemas['Reviewer']; onsaved: () => Promise<unknown>; onclose: () => void } = $props();
  // The dialog lives as long as its question.
  // svelte-ignore state_referenced_locally
  const { enabled, tool, default_focus } = reviewer;
  // svelte-ignore state_referenced_locally
  let draft = $state({
    model: enabled ? reviewer.model : ('sonnet' as const), key: '', focus: reviewer.focus || default_focus,
    /** Null while a field is empty. */
    limits: { minutes: reviewer.minutes || 10, budget_usd: reviewer.budget_usd || 2, daily: reviewer.daily || 20 } as Record<Limit, number | null>,
  });
  const rangeProblem = (name: Limit) => {
    const [min, max] = RANGES[name];
    const value = draft.limits[name];
    return (value === null || !Number.isInteger(value) || value < min || value > max) && t('range', { min, max });
  };

  const form = new Form(async () => {
    const { model, key, focus, limits } = draft;
    if (!form.check({ key: !enabled && !key.trim() && t('noKey'), focus: !focus.trim() && t('noFocus'), ...Object.fromEntries(LIMITS.map((name) => [name, rangeProblem(name)])) })) return;
    await ok(api.PUT('/coding/workspaces/{id}/reviewer', { params: { path: { id: workspace } }, body: { tool, model, focus: focus.trim(), ...(limits as Record<Limit, number>), ...(key.trim() && { key: key.trim() }) } }));
    await onsaved();
    onclose();
  }, ['model', 'key', 'focus', ...LIMITS]);
  const hidden = $derived(['focus', ...LIMITS].some((name) => form.field(name)));
</script>

{#snippet limit(name: Limit, label: string, help?: string)}
  <TextField {label} {help} type="number" step="1" min={RANGES[name][0]} max={RANGES[name][1]} inputmode="numeric" required bind:value={draft.limits[name]} error={form.field(name)} />
{/snippet}

<Dialog title={t(enabled ? 'titleChange' : 'titleOn')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <Select label={t('model')} bind:value={draft.model} options={(['haiku', 'sonnet', 'opus'] as const).map((value) => ({ value, label: t(value) }))} error={form.field('model')} />
    <div>
      <PasswordField label={t('key')} name="anthropic-key" help={t(enabled ? 'keyKeep' : 'keyHelp')} bind:value={draft.key} autocomplete="off" required={!enabled} error={form.field('key')} />
      <p class="help"><a class="link" href="https://console.anthropic.com/" target="_blank" rel="noopener noreferrer">{t('keyLink')} <span class="sr-only">{t('newTab')}</span></a></p>
    </div>
    <Notice type="info"><p class="font-medium">{t('leaves')}</p><p>{t('leavesText')}</p></Notice>
    <Section title={t('more')} folded reveal={hidden}>
      <div class="grid gap-4 p-4">
        <div class="grid items-start gap-4 sm:grid-cols-2">{@render limit('minutes', t('minutes'))}{@render limit('daily', t('daily'))}</div>
        {@render limit('budget_usd', t('budget'), t('budgetHelp'))}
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
