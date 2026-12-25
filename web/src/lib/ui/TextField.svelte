<script lang="ts">
  import type { HTMLInputAttributes } from 'svelte/elements';
  import Field from './Field.svelte';

  type Props = Omit<HTMLInputAttributes, 'value' | 'class'> & {
    label: string;
    value: string | number | null | undefined;
    help?: string;
    error?: string;
    /** Identifiers, paths and codes. */
    mono?: boolean;
    class?: string;
  };
  let { label, value = $bindable(), help, error, required = false, mono = false, class: classes, ...rest }: Props = $props();
</script>

<Field {label} {help} {error} required={required ?? false} class={classes}>
  {#snippet children(control)}
    <input class="input {mono ? 'font-mono' : ''}" {...rest} {...control} bind:value />
  {/snippet}
</Field>
