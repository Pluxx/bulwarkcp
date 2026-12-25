<script lang="ts">
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Select from '#lib/ui/Select.svelte';
  import { isOffered, isUsable } from './providers.ts';
  import ProviderDialog from './ProviderDialog.svelte';

  const t = messages('ai.choice', { label: 'Provider', none: 'Choose a provider', without: '{name} (no key yet)', withoutServer: '{name} (not set up)', noKey: 'No key is stored for {name}.', noServer: 'The address of your server is missing.', enter: 'Enter key', setUp: 'Enter address' });
  type Props = { settings: Schemas['AiSettings']; value: string; onchoose: (provider: string) => void; disabled?: boolean; error?: string | undefined };
  /** Who answers. Nothing is chosen in advance; a missing key can be entered here. */
  let { settings, value, onchoose, disabled = false, error }: Props = $props();
  const chosen = $derived(settings.providers.find(({ id }) => id === value));
  const missing = $derived(chosen && !isUsable(chosen) ? chosen : undefined);
  let editing = $state(false);
  const options = $derived([
    { value: '', label: t('none') },
    ...settings.providers.filter((one) => isOffered(one) || one.id === value).map((one) => ({ value: one.id, label: isUsable(one) ? one.name : t(one.own ? 'withoutServer' : 'without', { name: one.name }) })),
    ...(value && !chosen ? [{ value, label: value === settings.provider ? settings.provider_name : value }] : []),
  ]);
</script>

<div>
  <Select label={t('label')} bind:value={() => value, onchoose} {options} {disabled} error={error} />
  {#if missing && isOffered(missing) && !disabled}
    <p class="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-[13px]"><span>{missing.own ? t('noServer') : t('noKey', { name: missing.name })}</span><button type="button" class="btn btn-sm" onclick={() => (editing = true)}>{t(missing.own ? 'setUp' : 'enter')}</button></p>
  {/if}
</div>
{#if editing && chosen}<ProviderDialog provider={chosen} onclose={() => (editing = false)} />{/if}
