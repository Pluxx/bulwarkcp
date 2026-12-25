<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from './Icon.svelte';

  type Control = { id: string; 'aria-describedby': string | undefined; 'aria-invalid': 'true' | undefined; required: boolean };
  type Props = {
    label: string;
    help?: string;
    error?: string;
    required?: boolean;
    class?: string;
    /** Spread the attributes on the control: `{#snippet children(control)}<input class="input" {...control} />{/snippet}` */
    children: Snippet<[Control]>;
  };
  let { label, help, error, required = false, class: classes = '', children }: Props = $props();
  const id = $props.id();
  const describedBy = $derived([error && `${id}-error`, help && `${id}-help`].filter(Boolean).join(' ') || undefined);
</script>

<div class="min-w-0 {classes}">
  <label class="label" for={id}>{label}</label>
  {@render children({ id, 'aria-describedby': describedBy, 'aria-invalid': error ? 'true' : undefined, required })}
  {#if error}
    <p id="{id}-error" class="mt-1 flex items-start gap-1 text-xs text-danger"><Icon name="circle-alert" class="mt-px size-3.5" />{error}</p>
  {/if}
  {#if help}<p id="{id}-help" class="help">{help}</p>{/if}
</div>
