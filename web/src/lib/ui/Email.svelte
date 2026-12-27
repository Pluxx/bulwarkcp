<script lang="ts">
  import { hideLater } from '#lib/emails.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { maskEmails } from '#lib/mask.ts';
  import Icon from './Icon.svelte';

  const t = messages('ui.email', { show: 'Show the whole address: {email}' });
  /** An address that one can show, where two people could look the same. */
  let { email }: { email: string } = $props();
  const masked = $derived(maskEmails(email));
  let shown = $state(false);
  $effect(() => (shown ? hideLater(() => (shown = false)) : undefined));
</script>

<span class="break-all">{shown ? email : masked}</span>{#if masked !== email}<button type="button" class="ms-1 inline-flex size-6 items-center justify-center rounded-sm align-middle text-subtle hover:text-fg" aria-label={t('show', { email: masked })} aria-pressed={shown} onclick={() => (shown = !shown)}><Icon name={shown ? 'eye-off' : 'eye'} class="size-3.5" /></button>{/if}
