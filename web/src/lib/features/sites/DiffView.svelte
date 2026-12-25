<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import { diffLines, foldDiff } from './diff.ts';

  const t = messages('sites.diff', { same: 'No difference', skipped: 'one unchanged line|{count} unchanged lines', added: 'added', removed: 'removed' });
  /** Two texts as one list of lines. The sign tells added from removed, the colour only repeats it. */
  let { before, after, label, class: classes = 'max-h-96' }: { before: string; after: string; label: string; class?: string } = $props();
  const parts = $derived(foldDiff(diffLines(before, after)));
  const LOOK = { '+': ['bg-success/10', 'text-success'], '-': ['bg-danger/10', 'text-danger'], ' ': ['', 'text-subtle'] } as const;
</script>

<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
<div class="log overflow-auto rounded-md border border-border bg-surface py-1 focus-visible:-outline-offset-2 {classes}" role="region" aria-label={label} tabindex="0">
  {#if parts.every((part) => 'skipped' in part)}<p class="px-3 text-subtle">{t('same')}</p>{:else}
    <div class="w-max min-w-full">
      {#each parts as part, i (i)}
        {#if 'skipped' in part}<div class="border-y border-border bg-surface-2 px-3 text-muted">{t('skipped', { count: part.skipped })}</div>
        {:else}<div class="flex px-3 whitespace-pre {LOOK[part.sign][0]}"><span class="w-4 shrink-0 font-semibold {LOOK[part.sign][1]}" aria-hidden="true">{part.sign}</span>{#if part.sign !== ' '}<span class="sr-only">{part.sign === '+' ? t('added') : t('removed')}: </span>{/if}<span>{part.text}</span></div>{/if}
      {/each}
    </div>
  {/if}
</div>
