<script lang="ts">
  import { tick } from 'svelte';
  import { createQuery } from '@tanstack/svelte-query';
  import { goto } from '$app/navigation';
  import type { Schemas } from '#lib/api/types.ts';
  import { dollars, duration } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { maskEmails } from '#lib/mask.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import CopyButton from '#lib/ui/CopyButton.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import State from '#lib/ui/State.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { codingOptions, consoleName, toolName, type Console } from './queries.ts';
  import { bySeverity, listOf, modelName, placeOf, withLead } from './review.ts';
  import ReviewSend from './ReviewSend.svelte';

  const t = messages('coding.reviewResult', {
    found: '1 finding|{count} findings', none: 'No mistakes found', serious: 'Serious', medium: 'Medium', small: 'Small', list: 'Findings', cut: 'The changes were too long for one check, so the reviewer saw only a part of them. Push more often to keep checks small.',
    leftOut: '1 file was left out, because it is too large, not text, or could hold passwords.|{count} files were left out, because they are too large, not text, or could hold passwords.', doubt: 'A reviewer misses things and is sometimes wrong. A check without findings is no proof.',
    send: 'Send 1 to the agent|Send {count} to the agent', copy: 'Copy', noConsole: 'No console of this workspace waits for a message now, so copy the findings and paste them into one.', sent: 'Sent to {name}', open: 'Open console', noCost: 'Cost not reported',
  });
  const SIGNS = { serious: 'critical', medium: 'warning', small: 'info' };
  let { workspace, folder, review }: { workspace: number; folder: string; review: Schemas['Review'] } = $props();
  const uid = $props.id();
  const findings = $derived(bySeverity(review.findings));
  /** Places in the sorted list. The component is new for every answer. */
  // svelte-ignore state_referenced_locally
  let picked = $state(findings.flatMap(({ severity }, i) => (severity === 'small' ? [] : [i])));
  const chosen = $derived(findings.filter((_, i) => picked.includes(i)));

  const coding = createQuery(() => codingOptions());
  const tools = $derived(coding.data?.tools ?? []);
  /** Those of this project first. */
  const consoles = $derived((coding.data?.workspaces.find(({ id }) => id === workspace)?.consoles ?? []).filter(({ replies }) => replies).toSorted((a, b) => Number(b.folder === folder) - Number(a.folder === folder)));
  /** As they were when the dialog opened, so that it stays while an agent begins to work. */
  let sending = $state.raw<Console[]>();
  let heading: HTMLElement;
  async function sent(console: Console, count: number) {
    sending = undefined;
    picked = picked.toSorted((a, b) => a - b).slice(count);
    toast(t('sent', { name: consoleName(tools, console) }), { type: 'success', fades: true, action: { label: t('open'), run: () => void goto(`/coding/${workspace}?console=${console.id}`) } });
    await tick();
    heading.focus(); // the button goes away when no console waits any more
  }
</script>

<section class="card" aria-labelledby="{uid}-title">
  <header class="px-4 pt-3.5 pb-3">
    <h2 id="{uid}-title" bind:this={heading} tabindex="-1" class="text-[15px] font-semibold">{findings.length ? t('found', { count: findings.length }) : t('none')}</h2>
    <p class="flex flex-wrap gap-x-3 text-xs text-muted tabular-nums"><Time at={review.at} /><span>{toolName(tools, review.tool)}</span><span class="min-w-0 [overflow-wrap:anywhere]">{modelName(review.model)}</span><span>{duration(review.seconds)}</span><span>{review.cost_cents ? dollars(review.cost_cents / 100) : t('noCost')}</span></p>
  </header>
  {#if review.cut}<div class="px-4 pb-3"><Notice type="warning">{t('cut')}</Notice></div>{/if}
  {#if findings.length}
    <!-- Words of a model about foreign code: always plain text. -->
    <ul class="divide-y divide-border border-y border-border" aria-label={t('list')}>
      {#each findings as finding, i (i)}
        <li class="flex items-start gap-3 px-4 py-3 text-[13px]">
          <span class="flex h-6 items-center"><input id="{uid}-{i}" type="checkbox" class="checkbox" value={i} bind:group={picked} /></span>
          <label for="{uid}-{i}" class="grid min-w-0 flex-1 gap-1">
            <span class="flex flex-wrap items-center gap-x-3 gap-y-1"><State state={SIGNS[finding.severity]} label={t(finding.severity)} />{#if finding.file}<code class="min-w-0 text-xs break-all">{placeOf(finding)}</code>{/if}</span>
            <span class="[overflow-wrap:anywhere]">{maskEmails(finding.problem)}</span>
          </label>
        </li>
      {/each}
    </ul>
  {/if}
  <div class="grid gap-3 px-4 py-3">
    {#if findings.length && coding.data}
      {#if consoles.length}
        <div><button type="button" class="btn btn-sm btn-primary" disabled={!chosen.length} onclick={() => (sending = consoles)}>{t('send', { count: chosen.length })}</button></div>
      {:else if chosen.length}
        <div class="flex flex-wrap items-center gap-x-3 gap-y-2"><CopyButton text label={t('copy')} value={withLead(listOf(chosen).text)} /><p class="min-w-0 flex-1 basis-48 text-[13px] text-muted">{t('noConsole')}</p></div>
      {/if}
    {/if}
    <div class="grid gap-1 text-xs text-muted">
      {#if review.left_out}<p>{t('leftOut', { count: review.left_out })}</p>{/if}
      <p>{t('doubt')}</p>
    </div>
  </div>
</section>
{#if sending}<ReviewSend consoles={sending} {tools} findings={chosen} onsent={sent} onclose={() => (sending = undefined)} />{/if}
