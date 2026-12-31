<script lang="ts">
  import { theme } from '#lib/theme.svelte.ts';
  import { createAttackMap, type AttackMap, type Scene } from './map.ts';

  /** `onpick` gets the place of a click. Coordinates can be typed as well, so the map itself needs no keys. */
  let { label, routes, home, paused, onpick }: { label: string } & Scene = $props();
  let map = $state.raw<AttackMap>();

  $effect(() => map?.show({ routes, home, paused, onpick }));
  $effect(() => {
    void theme.current;
    map?.repaint();
  });
</script>

<div class="relative aspect-5/2 overflow-hidden {onpick ? 'cursor-crosshair' : ''}" role="img" aria-label={label}
  {@attach (host) => {
    const created = (map = createAttackMap(host));
    return () => created.destroy();
  }}></div>
