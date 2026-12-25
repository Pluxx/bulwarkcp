<script lang="ts">
  import type { HTMLTextareaAttributes } from 'svelte/elements';
  import Field from './Field.svelte';

  type Props = Omit<HTMLTextareaAttributes, 'value' | 'class'> & {
    label: string;
    value: string;
    help?: string;
    error?: string;
    /** Addresses, keys and codes. */
    mono?: boolean;
    class?: string;
  };
  let { label, value = $bindable(), help, error, required = false, mono = false, rows = 3, class: classes, ...rest }: Props = $props();
</script>

<Field {label} {help} {error} required={required ?? false} class={classes}>
  {#snippet children(control)}
    <textarea class="textarea {mono ? 'font-mono' : ''}" {rows} {...rest} {...control} bind:value></textarea>
  {/snippet}
</Field>
