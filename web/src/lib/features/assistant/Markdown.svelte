<script lang="ts">
  import { parseMarkdown, type Inline } from './markdown.ts';

  /** An answer of the AI. It is untrusted: only text and these few elements, and every link shows where it goes. */
  let { text }: { text: string } = $props();
  const blocks = $derived(parseMarkdown(text));
  const INDENT = ['', 'ms-4', 'ms-8', 'ms-12'];
</script>

{#snippet content(parts: Inline[])}
  {#each parts as part, i (i)}
    {#if part.kind === 'code'}<code class="bg-surface-2 px-1 text-xs">{part.text}</code>
    {:else if part.kind === 'bold'}<strong class="font-semibold">{part.text}</strong>
    {:else if part.kind === 'italic'}<em>{part.text}</em>
    {:else if part.kind === 'link'}{#if part.text !== part.href}{part.text}{': '}{/if}<a class="link wrap-anywhere" href={part.href} target="_blank" rel="noopener noreferrer">{part.href}</a>
    {:else}{part.text}{/if}
  {/each}
{/snippet}

<div class="grid grid-cols-1 gap-2 text-[13px] wrap-anywhere">
  {#each blocks as block, i (i)}
    {#if block.kind === 'heading'}<h3 class="mt-1 font-semibold">{@render content(block.inline)}</h3>
    {:else if block.kind === 'code'}
      <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
      <pre class="overflow-x-auto rounded-md border border-border bg-surface-2 p-2 text-xs" tabindex="0">{block.text}</pre>
    {:else if block.kind === 'list'}
      <svelte:element this={block.ordered ? 'ol' : 'ul'} class="ps-5 {block.ordered ? 'list-decimal' : 'list-disc'}" start={block.ordered && block.start !== 1 ? block.start : undefined}>
        {#each block.items as item, n (n)}<li class={INDENT[item.depth]}>{@render content(item.inline)}</li>{/each}
      </svelte:element>
    {:else}<p class="whitespace-pre-line">{@render content(block.inline)}</p>{/if}
  {/each}
</div>
