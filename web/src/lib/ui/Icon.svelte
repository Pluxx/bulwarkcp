<script lang="ts">
  import sprite from './icons.svg';
  import type { IconName } from './icons.ts';

  /** Decorative: the name of the control belongs in text or aria-label. New icons: scripts/icons.txt, then `pnpm gen`. */
  let { name, class: classes = 'size-4' }: { name: IconName; class?: string } = $props();
</script>

<svg class="shrink-0 {/\bsize-/.test(classes) ? '' : 'size-4'} {classes}" aria-hidden="true" focusable="false"><use href="{sprite}#{name}" /></svg>
