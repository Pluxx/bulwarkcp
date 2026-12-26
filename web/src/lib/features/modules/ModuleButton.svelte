<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import type { Button } from './module.ts';

  const t = messages('modules.button', { of: '{label}: {name}' });
  /** In a row it is small, never filled, and `of` says to screen readers which row it belongs to. Without `onclick` it submits its form. */
  let { button, busy, of, onclick }: { button: Button; busy: boolean; of?: string; onclick?: () => void } = $props();
  const look = $derived(button.danger ? 'btn-danger' : button.primary && of === undefined ? 'btn-primary' : '');
</script>

<button type={onclick ? 'button' : 'submit'} class="btn max-w-full {of === undefined ? '' : 'btn-sm'} {look}" aria-label={of ? t('of', { label: button.label, name: of }) : undefined} aria-busy={busy} {onclick}>
  {#if busy}<Icon name="loader" class="spin" />{/if}<span class="truncate">{button.label}</span>
</button>
