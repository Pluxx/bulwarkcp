<script lang="ts">
  import { readQr } from './qr.ts';

  /** Draws a QR code of the server, black on white in both themes, because many cameras can't read it the other way round. */
  let { svg, label, class: classes = '' }: { svg: string; label: string; class?: string } = $props();
  const qr = $derived(readQr(svg));
</script>

<svg viewBox="0 0 {qr.size} {qr.size}" class={classes} role="img" aria-label={label} shape-rendering="crispEdges">
  <path d="M0 0h{qr.size}v{qr.size}H0z" fill="#fff" /><path d={qr.path} fill="#000" />
</svg>
