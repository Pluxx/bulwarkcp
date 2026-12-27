<script lang="ts">
  /** A number whose digits roll to a new value. `still` shows it at once, e.g. while somebody moves over a chart. */
  let { text, still = false }: { text: string; still?: boolean } = $props();
  /** Counted from the end, so that ones stay ones when a number gets longer. */
  const parts = $derived([...text].map((char, i, all) => ({ char, place: all.length - i })));
</script>

<span class="roll {still ? 'is-still' : ''}"><span class="sr-only">{text}</span>{#each parts as { char, place } (place)}{#if char >= '0' && char <= '9'}<span class="digit" aria-hidden="true" style:--digit={char}></span>{:else}<span data-char={char} aria-hidden="true"></span>{/if}{/each}</span>
