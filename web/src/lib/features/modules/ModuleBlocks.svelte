<script lang="ts">
  import Notice from '#lib/ui/Notice.svelte';
  import ModuleButton from './ModuleButton.svelte';
  import ModuleForm from './ModuleForm.svelte';
  import ModuleTable from './ModuleTable.svelte';
  import type { Block, Button } from './module.ts';

  const NOTICE = { info: 'info', warning: 'warning', danger: 'error', success: 'success' } as const;
  let { blocks, pressed, onpress }: { blocks: Block[]; /** The button whose answer is awaited. */ pressed?: Button; onpress: (button: Button, values?: Record<string, string>) => void } = $props();
</script>

{#each blocks as block, i (i)}
  {#if block.kind === 'heading'}<h2 class="text-[15px] font-semibold break-words not-first:mt-2">{block.text}</h2>
  {:else if block.kind === 'text'}<p class="max-w-prose text-[13px] break-words whitespace-pre-line">{block.text}</p>
  {:else if block.kind === 'notice'}<Notice type={NOTICE[block.tone ?? 'info']}><p class="break-words whitespace-pre-line">{block.text}</p></Notice>
  {:else if block.kind === 'table'}
    <!-- The name of a table is all that says what it lists when there is no heading. -->
    {#if block.caption && blocks[i - 1]?.kind !== 'heading'}<h2 class="text-[15px] font-semibold break-words not-first:mt-2">{block.caption}</h2>{/if}
    <ModuleTable {block} {pressed} {onpress} />
  {:else if block.kind === 'form' && block.buttons?.[0]}<ModuleForm fields={block.fields ?? []} button={block.buttons[0]} {pressed} {onpress} />
  {:else if block.kind === 'buttons' && block.buttons?.length}
    <div class="flex flex-wrap gap-2">{#each block.buttons as button, at (at)}<ModuleButton {button} busy={pressed === button} onclick={() => onpress(button)} />{/each}</div>
  {/if}
{/each}
