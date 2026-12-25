<script lang="ts">
  import Field from '#lib/ui/Field.svelte';

  type Props = { label: string; value: string; help?: string; error?: string; rows?: number; placeholder?: string; required?: boolean };
  /** A list, one entry per line: quick to paste into and to edit. */
  let { label, value = $bindable(), help, error, rows = 3, placeholder, required }: Props = $props();
</script>

<Field {label} {help} {error} {required}>
  {#snippet children(control)}<textarea class="textarea min-h-0 font-mono text-[13px]" {rows} {placeholder} autocomplete="off" autocapitalize="off" spellcheck="false" wrap="off" {...control} bind:value></textarea>{/snippet}
</Field>
