<script lang="ts">
  import type { Snippet } from 'svelte';

  type Props = { label: string; checked: boolean; help?: string; disabled?: boolean; indeterminate?: boolean; name?: string; onchange?: (checked: boolean) => void; children?: Snippet };
  let { label, checked = $bindable(), help, disabled = false, indeterminate = false, name, onchange, children }: Props = $props();
  const id = $props.id();
</script>

<div class="flex items-start gap-2">
  <span class="flex h-6 items-center">
    <input {id} type="checkbox" class="checkbox" {name} {disabled} {indeterminate} bind:checked aria-describedby={help ? `${id}-help` : undefined} onchange={() => onchange?.(checked)} />
  </span>
  <div class="min-w-0">
    <label for={id} class="block min-h-6 py-0.5 text-[13px]">{label}{@render children?.()}</label>
    {#if help}<p id="{id}-help" class="help mt-0">{help}</p>{/if}
  </div>
</div>
