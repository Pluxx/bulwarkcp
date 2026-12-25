<script lang="ts">
  import type { Schemas } from '#lib/api/types.ts';
  import { dollars } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Select from '#lib/ui/Select.svelte';
  import TextField from '#lib/ui/TextField.svelte';

  const t = messages('ai.model', {
    price: '{name}: {input} in, {output} out', other: 'Another model', id: '{label}: ID', idHelp: 'As the provider writes it. Its price isn’t known here, so the budget counts it at a high rate.', ownHelp: 'As the server calls it, for example qwen3:8b.', none: 'Choose a model',
  });
  type Props = { label: string; value: string; models: readonly Schemas['AiModel'][]; /** Text for "no choice of its own"; without it one has to be chosen. */ same?: string; help?: string; disabled?: boolean; error?: string | undefined };
  /** One of the listed models with its price, or any other by its ID. An own server lists none. */
  let { label, value = $bindable(), models, same, help, disabled = false, error }: Props = $props();
  /** No ID can look like this. */
  const OTHER = '*';
  let byHand = $state(false);
  const typing = $derived(byHand || (value !== '' && !models.some(({ id }) => id === value)));
  const text = { mono: true, maxlength: 80, autocomplete: 'off', autocapitalize: 'off', spellcheck: false } as const;

  function choose(next: string) {
    byHand = next === OTHER;
    value = byHand ? '' : next;
  }
</script>

{#if models.length}
  <div class="grid gap-2">
    <Select {label} bind:value={() => (typing ? OTHER : value), choose} {help} {disabled} error={typing ? undefined : error} options={[...(same !== undefined || !value ? [{ value: '', label: same ?? t('none') }] : []), ...models.map(({ id, name, input, output }) => ({ value: id, label: t('price', { name, input: dollars(input), output: dollars(output) }) })), { value: OTHER, label: t('other') }]} />
    {#if typing}<TextField label={t('id', { label })} bind:value help={t('idHelp')} {...text} {disabled} {error} oninput={() => (byHand = true)} />{/if}
  </div>
{:else}
  <TextField {label} bind:value help={same === undefined ? (disabled ? undefined : t('ownHelp')) : help} placeholder={same} {...text} required={same === undefined} {disabled} {error} />
{/if}
