<script lang="ts">
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Section from '#lib/ui/Section.svelte';
  import State from '#lib/ui/State.svelte';
  import { forgetProvider, isOffered, isStored, isUsable, type AiProvider } from './providers.ts';
  import ProviderDialog from './ProviderDialog.svelte';

  const t = messages('ai.providers', {
    title: 'Providers', text: 'You need an account at one of them, or a server of your own. Entering a key sends no data yet.', where: '{company}, {country}', ownText: 'Ollama, vLLM or another server that you run',
    keySet: 'Key stored', noKey: 'No key', ready: 'Set up', notReady: 'Not set up', region: 'Region: {region}', format: 'Format: {format}', withKey: 'with a key',
    consents: 'Consent for: {purposes}', assistant: 'assistant', logcheck: 'log check', gone: 'The module no longer offers this provider.',
    enter: 'Enter key', enterLabel: 'Enter key for {name}', setUp: 'Set up', setUpLabel: 'Set up {name}', change: 'Change', changeLabel: 'Change {name}', remove: 'Remove {name}',
    removeTitle: 'Remove {name}?', removeBody: 'Its key, address and consents are deleted on this server. Whatever uses it stops until you choose another provider. The key itself stays valid until you delete it at the provider.', removeAction: 'Remove provider', removed: 'Provider removed',
  });
  /** For owners: who can be asked, and what is stored to get in. */
  let { settings }: { settings: Schemas['AiSettings'] } = $props();
  const ready = $derived(settings.module === 'ready');
  let editing = $state.raw<AiProvider>();

  const nameOf = (list: readonly Schemas['AiChoice'][], id: string) => list.find((one) => one.id === id)?.name ?? id;
  const details = (one: AiProvider) => [
    one.region && t('region', { region: nameOf(one.regions, one.region) }), one.own && one.format && t('format', { format: nameOf(one.formats, one.format) }), one.own && one.key_set && t('withKey'),
    one.consents.length && t('consents', { purposes: one.consents.map((purpose) => t(purpose)).join(', ') }), ready && !isOffered(one) && t('gone'),
  ].filter(Boolean).join(' · ');

  async function remove({ id, name }: AiProvider) {
    if (!(await confirmAction({ title: t('removeTitle', { name }), body: t('removeBody'), action: t('removeAction'), danger: true }))) return;
    await attempt(async () => {
      await forgetProvider(id);
      toast(t('removed'), { type: 'success' });
    });
  }
</script>

<Section title={t('title')} text={t('text')}>
  <ul class="divide-y divide-border border-t border-border">
    {#each settings.providers as one (one.id)}
      {const usable = $derived(isUsable(one))}
      <li class="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-2.5">
        <div class="min-w-0 flex-1 basis-56">
          <h3 class="text-[13px] font-medium">{one.name}</h3>
          <p class="text-xs text-muted">{#if one.own}{#if one.base_url}<span class="font-mono break-all">{one.base_url}</span>{:else}{t('ownText')}{/if}{:else if one.company}{t('where', { company: one.company, country: one.country })}{/if}</p>
          {#if details(one)}<p class="text-xs text-muted">{details(one)}</p>{/if}
        </div>
        <State state={usable ? 'active' : 'none'} label={one.own ? t(usable ? 'ready' : 'notReady') : t(usable ? 'keySet' : 'noKey')} />
        <div class="flex items-center gap-1">
          {#if ready && isOffered(one)}
            {#if usable}<button type="button" class="btn btn-sm" aria-label={t('changeLabel', { name: one.name })} onclick={() => (editing = one)}>{t('change')}</button>
            {:else}<button type="button" class="btn btn-sm" aria-label={t(one.own ? 'setUpLabel' : 'enterLabel', { name: one.name })} onclick={() => (editing = one)}>{t(one.own ? 'setUp' : 'enter')}</button>{/if}
          {/if}
          {#if isStored(one)}<button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('remove', { name: one.name })} title={t('remove', { name: one.name })} onclick={() => remove(one)}><Icon name="trash" /></button>{/if}
        </div>
      </li>
    {/each}
  </ul>
</Section>
{#if editing}<ProviderDialog provider={editing} onclose={() => (editing = undefined)} />{/if}
