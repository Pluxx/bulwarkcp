<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { dollars } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import PasswordField from '#lib/ui/PasswordField.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { cents } from './money.ts';

  const t = messages('assistant.settings', {
    privacy: 'What leaves this server', consent: 'I agree that this data is sent to the provider', noConsent: 'The assistant needs your consent to send data.', enabled: 'Let people of this panel use the assistant',
    access: 'Provider', who: 'Who answers?', anthropic: 'Claude by Anthropic', own: 'A server of your own', address: 'Address of the server', addressHelp: 'It has to speak the Anthropic Messages API, as Ollama does. Example: http://10.0.0.5:11434', noAddress: 'Enter the address of the server.',
    key: 'API key', keyHelp: 'Stored encrypted and never shown again.', keepHelp: 'A key is stored. Leave this empty to keep it.', optional: 'Only if your server asks for one. Stored encrypted.', noKey: 'Enter an API key first.', removeKey: 'Remove key', removeTitle: 'Remove the API key?', removeBody: 'The assistant stops working until you enter a new one.', removed: 'API key removed',
    model: 'Model for conversations', small: 'Model for short tasks', smallHelp: 'Explains errors, writes drafts and summaries.', same: 'The same model', price: '{name}: {input} in, {output} out', priceHelp: 'Prices for a million tokens, without tax.', retention: '{name} is only available if the provider may keep the data for 30 days.', modelHelp: 'As the server calls it, for example qwen3:8b.', noModel: 'Enter the name of a model.',
    cost: 'Costs', budget: 'Budget per month in US dollars', budgetHelp: 'Used this month: {used}. At the limit the assistant pauses until the next month.', badBudget: 'Enter an amount such as 20 or 7.50.', free: 'Your own server costs nothing here, so there is no limit.',
    reach: 'What it may do', files: 'Read files of sites', filesHelp: 'Code and logs help it to find errors. Files with passwords, such as .env and wp-config.php, stay closed.', summary: 'Start the regular report with a summary', summaryHelp: 'Sends the text of the daily or weekly report to the provider.',
    save: 'Save settings', saved: 'Settings saved', onlyOwner: 'Only an owner can change these settings.',
  });
  let { settings }: { settings: Schemas['AiSettings'] } = $props();
  const inputOf = ({ enabled, consent, provider, base_url, model, small_model, budget_cents, files, summary }: Schemas['AiSettings']) => ({ enabled, consent, provider, base_url, model, small_model, files, summary, budget: String(budget_cents / 100), key: '' });
  // svelte-ignore state_referenced_locally
  let input = $state(inputOf(settings));
  // svelte-ignore state_referenced_locally
  let known = settings.enabled;
  // "Stop all AI" above the form changes this too; saving old input must not switch the assistant on again.
  $effect.pre(() => {
    if (settings.enabled !== known) input.enabled = known = settings.enabled;
  });
  const disabled = !allowed('updateAiSettings');
  const refresh = () => queryClient.invalidateQueries({ queryKey: keys.ai.settings });
  const own = $derived(input.provider === 'own');
  /** The stored key belongs to the stored provider and address. */
  const keyKept = $derived(settings.key_set && input.provider === settings.provider && (!own || input.base_url.trim() === settings.base_url));
  const models = $derived(settings.models ?? []);
  const choices = $derived([...models.map(({ id, name, input: read, output }) => ({ value: id, label: t('price', { name, input: dollars(read), output: dollars(output) }) })), ...[...new Set([input.model, input.small_model])].filter((id) => id && !models.some((model) => model.id === id)).map((id) => ({ value: id, label: id }))]);
  const keeping = $derived(models.filter(({ id, retention }) => retention && (id === input.model || id === input.small_model)).map(({ name }) => name));

  /** Another provider means other models and a new consent. */
  function choose(provider: 'anthropic' | 'own') {
    const back = provider === settings.provider;
    Object.assign(input, { provider, consent: back && settings.consent, model: back ? settings.model : provider === 'anthropic' ? (models[0]?.id ?? '') : '', small_model: back ? settings.small_model : '' });
  }

  const form = new Form(async () => {
    const [key, model, base_url, budget_cents] = [input.key.trim(), input.model.trim(), input.base_url.trim(), cents(input.budget)];
    const problems = {
      consent: input.enabled && !input.consent && t('noConsent'), base_url: own && !base_url && t('noAddress'), api_key: input.enabled && !own && !keyKept && !key && t('noKey'),
      model: !model && t('noModel'), budget_cents: budget_cents === undefined && t('badBudget'),
    };
    if (!form.check(problems)) return;
    const { enabled, consent, provider, files, summary } = input;
    await ok(api.PUT('/ai/settings', { body: { key_set: settings.key_set, enabled, consent, provider, base_url, model, small_model: input.small_model.trim(), budget_cents: budget_cents!, files, summary, ...(key && { api_key: key }) } }));
    input.key = '';
    await refresh();
    toast(t('saved'), { type: 'success' });
  }, ['consent', 'base_url', 'api_key', 'model', 'small_model', 'budget_cents']);

  async function removeKey() {
    if (!(await confirmAction({ title: t('removeTitle'), body: t('removeBody'), action: t('removeKey'), danger: true }))) return;
    await attempt(async () => {
      const { enabled: _, key: __, budget: ___, ...stored } = inputOf(settings);
      await ok(api.PUT('/ai/settings', { body: { ...stored, budget_cents: settings.budget_cents, key_set: false, enabled: false, api_key: '' } }));
      input.enabled = false;
      await refresh();
      toast(t('removed'), { type: 'success' });
    });
  }
</script>

<form class="grid max-w-3xl gap-4" novalidate onsubmit={form.submit}>
  {#if disabled}<Notice>{t('onlyOwner')}</Notice>{/if}
  {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
  <Section title={t('access')}>
    <div class="grid gap-4 p-4">
      <fieldset>
        <legend class="label">{t('who')}</legend>
        <div class="flex flex-wrap gap-x-6 text-[13px]">
          {#each ['anthropic', 'own'] as const as value (value)}
            <label class="flex min-h-7 items-center gap-2"><input type="radio" class="checkbox" name="provider" {value} {disabled} checked={input.provider === value} onchange={() => choose(value)} />{t(value)}</label>
          {/each}
        </div>
      </fieldset>
      {#if own}<TextField label={t('address')} type="url" bind:value={input.base_url} help={t('addressHelp')} class="max-w-md" mono maxlength={300} autocomplete="off" autocapitalize="off" spellcheck={false} required {disabled} error={form.field('base_url')} />{/if}
      {#if !disabled}
        <div class="max-w-md">
          <PasswordField label={t('key')} name="api_key" autocomplete="off" help={keyKept ? t('keepHelp') : own ? t('optional') : t('keyHelp')} bind:value={input.key} error={form.field('api_key')} />
          {#if keyKept}<button type="button" class="btn btn-sm mt-2" onclick={removeKey}>{t('removeKey')}</button>{/if}
        </div>
      {/if}
      {#if own}
        <div class="grid items-start gap-4 sm:grid-cols-2">
          <TextField label={t('model')} bind:value={input.model} help={t('modelHelp')} mono maxlength={80} autocomplete="off" autocapitalize="off" spellcheck={false} required {disabled} error={form.field('model')} />
          <TextField label={t('small')} bind:value={input.small_model} help={t('smallHelp')} placeholder={input.model} mono maxlength={80} autocomplete="off" autocapitalize="off" spellcheck={false} {disabled} error={form.field('small_model')} />
        </div>
      {:else}
        <div class="grid items-start gap-4 sm:grid-cols-2">
          <Select label={t('model')} bind:value={input.model} help={t('priceHelp')} options={choices} {disabled} error={form.field('model')} />
          <Select label={t('small')} bind:value={input.small_model} help={t('smallHelp')} options={[{ value: '', label: t('same') }, ...choices]} {disabled} error={form.field('small_model')} />
        </div>
        {#each keeping as name (name)}<p class="help -mt-2">{t('retention', { name })}</p>{/each}
      {/if}
    </div>
  </Section>
  <Section title={t('privacy')}>
    <div class="grid gap-3 p-4">
      <p class="text-[13px] whitespace-pre-line">{own ? settings.own_notice : settings.notice}</p>
      <Checkbox label={t('consent')} bind:checked={input.consent} {disabled} />
      {#if form.field('consent')}<Notice type="error">{form.field('consent')}</Notice>{/if}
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
    <div class="p-4">
      {#if own}<p class="text-[13px] text-muted">{t('free')}</p>
      {:else}<TextField label={t('budget')} inputmode="decimal" maxlength={9} autocomplete="off" bind:value={input.budget} help={t('budgetHelp', { used: dollars((settings.used_cents ?? 0) / 100) })} class="max-w-md" {disabled} error={form.field('budget_cents')} />{/if}
    </div>
  </Section>
  {#if !disabled}<div><SubmitButton label={t('save')} busy={form.busy} /></div>{/if}
</form>
