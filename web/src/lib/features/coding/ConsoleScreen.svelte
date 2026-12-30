<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import { readScreen } from './screen.ts';

  const t = messages('coding.screen', { soon: 'The picture comes in a moment.' });
  /** What a console showed last. The console itself is there for those who can't see the picture. */
  let { text }: { text?: string } = $props();
  const screen = $derived(text ? readScreen(text) : undefined);
</script>

<div class="screen" aria-hidden="true">
  {#if screen}<pre style:font-size="min(12px, calc(100cqw / {screen.columns * 0.61}))">{#each screen.pieces as piece, i (i)}<span style:color={piece.colour} style:background-color={piece.back} style:font-weight={piece.bold ? 700 : undefined}>{piece.text}</span>{/each}</pre>
  {:else}<p class="p-3 text-xs">{t('soon')}</p>{/if}
</div>

<style>
  .screen {
    container-type: inline-size;
    display: flex;
    flex-direction: column;
    justify-content: flex-end;
    aspect-ratio: 16 / 9;
    overflow: hidden;
    background: #16181d;
    color: #dcdfe4;
  }
  pre {
    margin-bottom: auto; /* a short screen begins at the top, a long one ends at the bottom */
    padding: 0.5em;
    font-family: 'JetBrains Mono', var(--o-font-mono);
    line-height: 1.25;
    white-space: pre;
  }
</style>
