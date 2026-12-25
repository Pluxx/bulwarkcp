<script lang="ts">
  import { untrack } from 'svelte';
  import type { Schemas } from '#lib/api/types.ts';
  import { changes } from '#lib/draft.svelte.ts';
  import Consent from '#lib/features/ai/Consent.svelte';
  import ModelField from '#lib/features/ai/ModelField.svelte';
  import ProviderChoice from '#lib/features/ai/ProviderChoice.svelte';
  import { ConsentDraft } from '#lib/features/ai/draft.svelte.ts';
  import { isUsable } from '#lib/features/ai/providers.ts';
  import { aiSettingsOptions, changeAiSettings, noticeOf } from '#lib/features/assistant/queries.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { dollars } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { cents } from './money.ts';

  const t = messages('assistant.settings', {
    who: 'Who answers?', noProvider: 'Choose a provider first.', noAccess: 'Enter a key for this provider first.', noServer: 'Enter the address of your server first.',
    model: 'Model for conversations', small: 'Model for short tasks', smallHelp: 'Explains errors, writes drafts and summaries.', same: 'The same model', priceHelp: 'Prices for a million tokens, without tax.', noModel: 'Enter the name of a model.', closes: 'Conversations with another provider or model can still be read, but not continued.',
    privacy: 'What leaves this server', noConsent: 'The assistant needs your consent to send data.', enabled: 'Let people of this panel use the assistant', paused: 'The assistant is switched on but can’t answer. It needs a provider with a key, a model and your consent.',
    cost: 'Costs', budget: 'Budget per month in US dollars', budgetAll: 'For everything that asks a model, also the log check. Used this month: {used}. At the limit all of it pauses until the next month.', badBudget: 'Enter an amount such as 20 or 7.50.', freeOwn: 'Your own server costs nothing here.',
    reach: 'What it may do', files: 'Read files of sites', filesHelp: 'Code and logs help it to find errors. Files with passwords, such as .env and wp-config.php, stay closed.', summary: 'Start the regular report with a summary', summaryHelp: 'Sends the text of the daily or weekly report to the provider.',
    save: 'Save settings', saved: 'Settings saved', onlyOwner: 'Only an owner can change these settings.',
    elsewhere: 'The settings were changed elsewhere since you started editing. Saving would overwrite that.', reload: 'Load the current settings',
  });
  /** Needs the LLM Module: without it nobody knows the providers and their models. */
  let { settings }: { settings: Schemas['AiSettings'] } = $props();
  const inputOf = ({ enabled, consent, provider, model, small_model, budget_cents, files, summary }: Schemas['AiSettings']) => ({ enabled, consent, provider, model, small_model, files, summary, budget: String(budget_cents / 100) });
  // svelte-ignore state_referenced_locally
  const draft = new ConsentDraft(inputOf(settings), settings.providers);
  const input = $derived(draft.value);
  // svelte-ignore state_referenced_locally
  let known = settings.enabled;
  function follow(fresh: Schemas['AiSettings']) {
    draft.update(inputOf(fresh), fresh.providers);
    // "Stop all AI" above the form changes this too; saving old input must not switch the assistant on again.
    if (fresh.enabled !== known) draft.adopt('enabled', (known = fresh.enabled));
  }
  $effect.pre(() => {
    const fresh = settings;
    untrack(() => follow(fresh));
  });
  const disabled = !allowed('updateAiSettings');
  const refresh = () => queryClient.invalidateQueries({ queryKey: keys.ai.settings });
  /** Only owners get the list; the others see the name and the notice of the chosen one. */
  const chosen = $derived(settings.providers.find(({ id }) => id === input.provider));

  /** Another provider means other models and a new consent. */
  function choose(provider: string) {
    const back = provider === settings.provider;
    const { default_model = '', small_model = '' } = settings.providers.find(({ id }) => id === provider) ?? {};
    draft.choose({ provider, consent: back && settings.consent, model: back ? settings.model : default_model, small_model: back ? settings.small_model : small_model }, settings.providers);
  }

  /** What the API takes. The provider and what belongs to it are one choice: a consent or model never ends up with the provider of somebody else. */
  const settingsOf = ({ enabled, files, summary, budget, provider, model, small_model, consent }: ReturnType<typeof inputOf>) => ({
    enabled, files, summary, budget_cents: cents(budget), service: { provider, model: model.trim(), small_model: small_model.trim(), consent },
  });

  const form = new Form(async () => {
    // Look once more, because an event can be lost. This can change the input, so everything else reads it afterwards.
    // Whoever has seen the notice may overwrite the other change.
    const warned = draft.elsewhere;
    const fresh = await queryClient.fetchQuery({ ...aiSettingsOptions(), staleTime: 0 });
    follow(fresh);
    if (draft.elsewhere && !warned) return;
    const sent = $state.snapshot(input);
    const next = settingsOf(sent);
    const provider = fresh.providers.find(({ id }) => id === sent.provider);
    const problems = {
      provider: sent.enabled && !sent.provider ? t('noProvider') : (sent.enabled || sent.consent) && !isUsable(provider) && t(provider?.own ? 'noServer' : 'noAccess'),
      consent: sent.enabled && !sent.consent && t('noConsent'), model: sent.provider !== '' && !next.service.model && t('noModel'), budget_cents: next.budget_cents === undefined && t('badBudget'),
    };
    if (!form.check(problems)) return;
    const { service, ...others } = changes(settingsOf(draft.base), next);
    await changeAiSettings({ ...others, ...service });
    draft.saved(sent);
    known = sent.enabled;
    await refresh();
    toast(t('saved'), { type: 'success' });
  }, ['provider', 'consent', 'model', 'small_model', 'budget_cents']);
</script>

<form class="grid gap-4" novalidate onsubmit={form.submit}>
  {#if disabled}<Notice>{t('onlyOwner')}</Notice>{/if}
  {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
  {#if settings.enabled && !settings.ready}<Notice type="warning">{t('paused')}</Notice>{/if}
  <Section title={t('who')}>
    <div class="grid gap-4 p-4">
      <ProviderChoice {settings} value={input.provider} onchoose={choose} {disabled} error={form.field('provider')} />
      {#if input.provider}
        {#key input.provider}
          <div class="grid items-start gap-4 sm:grid-cols-2">
            <ModelField label={t('model')} bind:value={input.model} models={chosen?.models ?? []} help={t('priceHelp')} {disabled} error={form.field('model')} />
            <ModelField label={t('small')} bind:value={input.small_model} models={chosen?.models ?? []} same={t('same')} help={t('smallHelp')} {disabled} error={form.field('small_model')} />
          </div>
        {/key}
        {#if settings.provider && (input.provider !== settings.provider || input.model !== settings.model)}<p class="help -mt-2">{t('closes')}</p>{/if}
      {/if}
    </div>
  </Section>
  <Section title={t('privacy')}>
    <div class="grid gap-3 p-4">
      {#if chosen}<Consent bind:checked={input.consent} sends={settings.sends} provider={chosen} models={[input.model, input.small_model]} again={draft.withdrawn} {disabled} error={form.field('consent')} />
      {:else}<p class="max-w-prose text-[13px] whitespace-pre-line">{noticeOf(settings)}</p>{/if}
      <Checkbox label={t('enabled')} bind:checked={input.enabled} {disabled} />
    </div>
  </Section>
  <Section title={t('reach')}>
    <div class="grid gap-3 p-4">
      <Checkbox label={t('files')} help={t('filesHelp')} bind:checked={input.files} {disabled} />
      <Checkbox label={t('summary')} help={t('summaryHelp')} bind:checked={input.summary} {disabled} />
    </div>
  </Section>
  <Section title={t('cost')}>
    <div class="grid gap-2 p-4">
      <TextField label={t('budget')} inputmode="decimal" maxlength={9} autocomplete="off" bind:value={input.budget} help={t('budgetAll', { used: dollars((settings.used_cents ?? 0) / 100) })} class="max-w-md" {disabled} error={form.field('budget_cents')} />
      {#if chosen?.own}<p class="text-[13px] text-muted">{t('freeOwn')}</p>{/if}
    </div>
  </Section>
  {#if draft.elsewhere}<Notice type="warning">{t('elsewhere')} <button type="button" class="link" onclick={() => { draft.restart(settings.providers); form.message = undefined; form.check({}); }}>{t('reload')}</button></Notice>{/if}
  {#if !disabled}<div><SubmitButton label={t('save')} busy={form.busy} /></div>{/if}
</form>
