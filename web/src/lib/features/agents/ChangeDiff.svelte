<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import { changeLines } from './change.ts';

  const t = messages('changes.diff', { label: 'What changes: {subject}', before: 'before', after: 'after' });
  /** What a proposal changes. The sign tells old from new, the colour only repeats it. */
  let { diff, subject }: { diff: string; subject: string } = $props();
  const LOOK = { '+': ['bg-success/10', 'text-success'], '-': ['bg-danger/10', 'text-danger'], ' ': ['', 'text-subtle'] } as const;
</script>

<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
<div class="log max-h-72 overflow-auto rounded-md border border-border bg-surface py-1 focus-visible:-outline-offset-2" role="region" aria-label={t('label', { subject })} tabindex="0">
  {#each changeLines(diff) as { sign, text }, i (i)}
    <div class="flex px-3 break-words whitespace-pre-wrap {LOOK[sign][0]}">
      <span class="w-4 shrink-0 font-semibold {LOOK[sign][1]}" aria-hidden="true">{sign}</span>{#if sign !== ' '}<span class="sr-only">{sign === '+' ? t('after') : t('before')}: </span>{/if}<span class="min-w-0 flex-1">{text}</span>
    </div>
  {/each}
</div>
