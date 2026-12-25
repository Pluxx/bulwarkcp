<script lang="ts">
  import { untrack } from 'svelte';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { changes } from '#lib/draft.svelte.ts';
  import Consent from '#lib/features/ai/Consent.svelte';
  import ModelField from '#lib/features/ai/ModelField.svelte';
  import ModuleNotice from '#lib/features/ai/ModuleNotice.svelte';
  import ProviderChoice from '#lib/features/ai/ProviderChoice.svelte';
  import { ConsentDraft } from '#lib/features/ai/draft.svelte.ts';
  import { isUsable } from '#lib/features/ai/providers.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { dollars } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { ensureIdentity } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import { logCheckOptions } from './logcheck.ts';

  const t = messages('logcheck.settings', {
    when: 'How often', day: 'Once a day', dayText: 'Early in the morning, before the regular report', six_hours: 'Every six hours', six_hoursText: 'Finds something sooner and does the work four times a day',
    ai: 'Assessment by an AI', aiText: 'The fixed rules always judge. A model can look at the numbers as well.', use: 'Let an AI assess the numbers, too', model: 'Model', modelHelp: 'A small model is enough. Prices for a million tokens, without tax.', budget: 'It uses the same monthly budget as the assistant: {budget}, of which {used} are used this month.',
    paused: 'The AI is switched on but isn’t asked. It needs a provider with a key, a model and your consent.', noProvider: 'Choose a provider first.', noAccess: 'Enter a key for this provider first.', noServer: 'Enter the address of your server first.', noModel: 'Choose a model.', noConsent: 'The AI needs your consent to get the numbers.',
    save: 'Save settings', saved: 'Settings saved', elsewhere: 'The settings were changed elsewhere since you started editing. Saving would overwrite that.', reload: 'Load the current settings',
  });
  /** `ai` has the providers with their keys, which the assistant shares. The choice and the consent are the log check's own. */
  let { page, ai }: { page: Schemas['LogCheckPage']; ai: Schemas['AiSettings'] } = $props();
  // svelte-ignore state_referenced_locally
  const draft = new ConsentDraft(page.settings, ai.providers);
  const input = $derived(draft.value);
  $effect.pre(() => {
    const [fresh, providers] = [page.settings, ai.providers];
    untrack(() => draft.update(fresh, providers));
  });
  const chosen = $derived(ai.providers.find(({ id }) => id === input.provider));

  function choose(provider: string) {
    const back = provider === page.settings.provider;
    draft.choose({ provider, consent: back && page.settings.consent, model: back ? page.settings.model : (ai.providers.find(({ id }) => id === provider)?.small_model ?? '') }, ai.providers);
  }

  /** The provider and what belongs to it are one choice. */
  const settingsOf = ({ every, ai, provider, model, consent }: Schemas['LogCheckSettings']) => ({ every, service: { ai, provider, model: model.trim(), consent } });

  const form = new Form(async () => {
    const warned = draft.elsewhere;
    const fresh = await queryClient.fetchQuery({ ...logCheckOptions(), staleTime: 0 });
    draft.update(fresh.settings, ai.providers);
    if (draft.elsewhere && !warned) return;
    const sent = $state.snapshot(input);
    const next = settingsOf(sent);
    if (!form.check(sent.ai ? {
      provider: !sent.provider ? t('noProvider') : !isUsable(chosen) && t(chosen?.own ? 'noServer' : 'noAccess'), model: sent.provider !== '' && !next.service.model && t('noModel'), consent: sent.provider !== '' && !sent.consent && t('noConsent'),
    } : {})) return;
    // Asked first, because this can take a while: what is sent along unchanged has to be current.
    await ensureIdentity();
    const current = await queryClient.fetchQuery({ ...logCheckOptions(), staleTime: 0 });
    const { service, ...others } = changes(settingsOf(draft.base), next);
    await ok(api.PUT('/log-check/settings', { body: { ...current.settings, ...others, ...service } }));
    draft.saved(sent);
    await Promise.all([keys.logCheck, keys.ai.settings].map((queryKey) => queryClient.invalidateQueries({ queryKey })));
    toast(t('saved'), { type: 'success' });
  }, ['provider', 'model', 'consent']);
  /** Without the module the fields are not there. */
  const hidden = $derived(['provider', 'model', 'consent'].map((name) => form.field(name)).find(Boolean));
</script>

<form class="grid max-w-3xl gap-4" novalidate onsubmit={form.submit}>
  {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
  <Section title={t('when')}>
    <div class="grid gap-2 p-4 sm:grid-cols-2" role="radiogroup" aria-label={t('when')}>
      {#each ['day', 'six_hours'] as const as value (value)}
        <label class="choice"><input type="radio" class="checkbox mt-0.5" name="every" {value} bind:group={input.every} aria-describedby="every-{value}" /><span class="min-w-0"><span class="block text-[13px] font-medium">{t(value)}</span><span id="every-{value}" class="help mt-0 block">{t(`${value}Text`)}</span></span></label>
      {/each}
    </div>
  </Section>
  <Section title={t('ai')} text={t('aiText')}>
    <div class="grid gap-4 p-4">
      <ModuleNotice state={ai.module} />
      {#if ai.module !== 'ready' && hidden}<Notice type="error">{hidden}</Notice>{/if}
      {#if ai.module === 'ready' || input.ai}
        <Checkbox label={t('use')} bind:checked={input.ai} onchange={(on) => { if (!on) input.consent = false; }} />
        {#if input.ai && ai.module === 'ready'}
          {#if page.settings.ai && !page.ai_ready}<Notice type="warning">{t('paused')}</Notice>{/if}
          <ProviderChoice settings={ai} value={input.provider} onchoose={choose} error={form.field('provider')} />
          {#if chosen}
            {#key input.provider}<ModelField label={t('model')} bind:value={input.model} models={chosen.models} help={t('modelHelp')} error={form.field('model')} />{/key}
            <Consent bind:checked={input.consent} sends={page.ai_sends} provider={chosen} models={[input.model]} again={draft.withdrawn} error={form.field('consent')} />
            {#if !chosen.own}<p class="text-[13px] text-muted">{t('budget', { budget: dollars(ai.budget_cents / 100), used: dollars((ai.used_cents ?? 0) / 100) })}</p>{/if}
          {/if}
        {/if}
      {/if}
    </div>
  </Section>
  {#if draft.elsewhere}<Notice type="warning">{t('elsewhere')} <button type="button" class="link" onclick={() => { draft.restart(ai.providers); form.message = undefined; form.check({}); }}>{t('reload')}</button></Notice>{/if}
  <div><SubmitButton label={t('save')} busy={form.busy} /></div>
</form>
