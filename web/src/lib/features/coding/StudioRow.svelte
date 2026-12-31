<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import { maskEmails } from '#lib/mask.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import State from '#lib/ui/State.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { toolName, type Coding } from './queries.ts';
  import { targetOf, type StudioItem } from './studio.ts';

  const t = messages('coding.studio.row', {
    waits: 'Asks for you', failed: 'Failed', ended: 'Its console has ended', quiet: 'Maybe finished', idle: 'Idle', works: 'At work', done: 'Done',
    review: 'Review', noFindings: 'Review: no findings', findings: 'Review: 1 finding|Review: {count} findings', all: 'whole workspace',
    console: 'Open console', look: 'Look at it', showFindings: 'Show findings', changes: 'Show changes',
  });
  const SIGNS = { waits: 'warning', failed: 'failed', ended: 'stopped', quiet: 'info', works: 'running', done: 'done' };
  let { item, coding }: { item: StudioItem; coding: Coding } = $props();
  const target = $derived(targetOf(item));
  const action = $derived(t(target.action === 'findings' ? 'showFindings' : target.action));
  const folder = $derived(item.folder === '.' ? t('all') : item.folder);
  const title = $derived.by(() => {
    if (item.kind === 'card') return maskEmails(item.title);
    if (item.kind === 'review') return item.state !== 'done' ? t('review') : item.findings ? t('findings', { count: item.findings }) : t('noFindings');
    const named = coding.workspaces.flatMap(({ consoles }) => consoles).find(({ id }) => id === item.console_id)?.title;
    return named || (item.folder === '.' ? item.workspace : item.folder);
  });
  const place = $derived([toolName(coding.tools, item.tool), item.workspace, folder].filter((part) => part && part !== title));
  /** A console without a task is just idle; there is nothing that could be finished. */
  const state = $derived(t(item.state === 'quiet' && item.kind === 'console' ? 'idle' : item.state));
</script>

<li class="group relative flex flex-wrap items-center gap-x-4 gap-y-1 px-4 py-2.5 transition-colors duration-350 hover:bg-surface-2">
  <div class="min-w-0 flex-1 basis-56">
    <!-- The link covers the row, so the words at its end needn't be a second one. -->
    <a class="inline-block min-h-6 text-[13px] leading-6 font-medium [overflow-wrap:anywhere] after:absolute after:inset-0" href={target.href} aria-label="{title}: {action}">{title}</a>
    <p class="flex flex-wrap gap-x-2 text-xs text-muted">{#each place as part, i (i)}<span class="min-w-0 [overflow-wrap:anywhere]">{part}</span>{/each}</p>
  </div>
  <p class="flex flex-wrap items-center gap-x-2 text-xs text-muted sm:w-72"><State state={SIGNS[item.state]} label={state} />{#if item.since}<Time at={item.since} />{/if}</p>
  <span class="ms-auto inline-flex items-center gap-1 text-[13px] text-muted group-hover:text-fg sm:w-36 sm:justify-end" aria-hidden="true">{action}<Icon name="chevron-right" class="size-3.5" /></span>
</li>
