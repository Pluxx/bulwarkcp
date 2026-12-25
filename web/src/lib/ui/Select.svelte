<script lang="ts" generics="V extends string | number">
  import type { HTMLSelectAttributes } from 'svelte/elements';
  import Field from './Field.svelte';

  type Props = Omit<HTMLSelectAttributes, 'value' | 'class'> & {
    label: string;
    value: V;
    options: { value: V; label: string; disabled?: boolean }[];
    help?: string;
    error?: string;
    class?: string;
  };
  let { label, value = $bindable(), options, help, error, required = false, class: classes, ...rest }: Props = $props();
</script>

<Field {label} {help} {error} required={required ?? false} class={classes}>
  {#snippet children(control)}
    <select class="select" {...rest} {...control} bind:value>
      {#each options as option (option.value)}
        <option value={option.value} disabled={option.disabled}>{option.label}</option>
      {/each}
    </select>
  {/snippet}
</Field>
