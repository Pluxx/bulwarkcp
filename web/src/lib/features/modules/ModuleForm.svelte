<script lang="ts">
  import Select from '#lib/ui/Select.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import ModuleButton from './ModuleButton.svelte';
  import { startValues, unique, type Button, type Field } from './module.ts';

  let { fields, button, pressed, onpress }: { fields: Field[]; button: Button; pressed?: Button; onpress: (button: Button, values: Record<string, string>) => void } = $props();
  const shown = $derived(unique(fields, ({ name }) => name));
  // svelte-ignore state_referenced_locally
  const values = $state(startValues(fields));
  /** The longest value that the API takes. */
  const MAX = 2000;

  function onsubmit(event: SubmitEvent) {
    event.preventDefault();
    onpress(button, Object.fromEntries(shown.map(({ name }) => [name, values[name] ?? ''])));
  }
</script>

<form class="card flex flex-wrap items-end gap-3 p-3" novalidate {onsubmit}>
  {#each shown as { name, label, type, options } (name)}
    {#if type === 'select'}<Select class="min-w-0 flex-1 basis-48" {label} bind:value={() => values[name] ?? '', (next) => (values[name] = next)} options={unique(options, ({ value }) => value)} />
    {:else}<TextField class="min-w-0 flex-1 basis-60" {label} type={type === 'search' ? 'search' : 'text'} bind:value={values[name]} maxlength={MAX} autocomplete="off" />{/if}
  {/each}
  <ModuleButton {button} busy={pressed === button} />
</form>
