<script lang="ts">
  import type { HTMLInputAttributes } from 'svelte/elements';
  import { maskEmails } from '#lib/mask.ts';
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
  let focused = $state(false);
  /** What covers an email address while nobody edits it. */
  const cover = $derived(!focused && typeof value === 'string' && maskEmails(value) !== value ? maskEmails(value) : '');
</script>

<Field {label} {help} {error} required={required ?? false} class={classes}>
  {#snippet children(control)}
    <div class="relative" onfocusin={() => (focused = true)} onfocusout={() => (focused = false)}>
      <input class="input {mono ? 'font-mono' : ''} {cover ? 'covered' : ''}" {...rest} {...control} bind:value />
      {#if cover}<span class="pointer-events-none absolute inset-0 flex items-center px-3 text-[13px] text-muted {mono ? 'font-mono' : ''}" aria-hidden="true"><span class="truncate">{cover}</span></span>{/if}
    </div>
  {/snippet}
</Field>
