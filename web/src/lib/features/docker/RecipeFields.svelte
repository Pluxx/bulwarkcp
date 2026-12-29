<script lang="ts">
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import PasswordField from '#lib/ui/PasswordField.svelte';
  import Select from '#lib/ui/Select.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import type { FieldValues } from './stack.ts';

  const t = messages('docker.fields', { newTab: '(opens a new tab)', generate: 'Leave it empty and the panel generates one. You can look it up later on the page of the stack.', keep: 'Stored. Leave it empty to keep it.' });
  /** `stored`: names of the secrets that the server has already. */
  let { fields, values = $bindable(), stored = [], error }: { fields: Schemas['RecipeField'][]; values: FieldValues; stored?: string[]; error: (name: string) => string | undefined } = $props();
</script>

<div class="grid items-start gap-4 sm:grid-cols-2">
  {#each fields as field (field.name)}
    {const problem = $derived(error(field.name))}
    {const link = $derived(field.help?.startsWith('https://') ? field.help : undefined)}
    <div>
      {#if field.type === 'bool'}
        <Checkbox label={field.label} help={link ? undefined : field.help} bind:checked={() => values[field.name] === 'true', (checked) => (values[field.name] = String(checked))} />
        {#if problem}<p class="mt-1 text-xs text-danger" role="alert">{problem}</p>{/if}
      {:else if field.type === 'select'}
        <Select label={field.label} help={field.help} bind:value={values[field.name]!} options={(field.options ?? []).map((value, i) => ({ value, label: field.option_labels?.[i] ?? value }))} error={problem} />
      {:else if field.type === 'password'}
        <PasswordField label={field.label} name="field-{field.name}" autocomplete="new-password" required={false} help={stored.includes(field.name) ? t('keep') : (field.help ?? t('generate'))} bind:value={values[field.name]!} error={problem} />
      {:else}
        <TextField label={field.label} help={field.help} inputmode={field.type === 'int' ? 'numeric' : undefined} bind:value={values[field.name]!} autocomplete="off" required={field.required} error={problem} />
      {/if}
      {#if link}<p class="help"><a class="link break-all" href={link} target="_blank" rel="noopener noreferrer">{link.replace('https://', '')} <span class="sr-only">{t('newTab')}</span></a></p>{/if}
    </div>
  {/each}
</div>
