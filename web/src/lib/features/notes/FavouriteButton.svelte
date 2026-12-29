<script lang="ts">
  import { tick } from 'svelte';
  import { attempt } from '#lib/attempt.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import { saveFavourite, type Kind } from './notes.ts';

  const t = messages('notes.favourite', { label: 'Favourite {name}' });
  let { kind, id, name, favourite = false }: { kind: Kind; id: number; name: string; favourite?: boolean } = $props();
  let button = $state<HTMLButtonElement>();

  async function toggle() {
    await attempt(() => saveFavourite(kind, id, !favourite));
    // The row moves to or from the top, which takes the focus from its button.
    await tick();
    if (!document.activeElement || document.activeElement === document.body) button?.focus();
  }
</script>

<button type="button" bind:this={button} class="btn btn-ghost btn-icon btn-sm shrink-0" aria-pressed={favourite} aria-label={t('label', { name })} onclick={toggle}>
  <Icon name={favourite ? 'star-filled' : 'star'} class={favourite ? 'text-warning' : ''} />
</button>
