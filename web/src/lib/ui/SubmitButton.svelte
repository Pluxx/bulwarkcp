<script lang="ts">
  import Icon from './Icon.svelte';

  /** The filled button of a form. While busy it keeps its width and its name. */
  let { label, busy = false, danger = false, disabled = false, class: classes = '' }: { label: string; busy?: boolean; danger?: boolean; disabled?: boolean; class?: string } = $props();
</script>

<button type="submit" class="btn {danger ? 'btn-danger' : 'btn-primary'} {classes}" {disabled} aria-busy={busy}>
  {#if busy}<Icon name="loader" class="spin" />{/if}{label}
</button>
