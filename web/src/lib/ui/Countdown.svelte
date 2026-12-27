<script lang="ts">
  import type { Snippet } from 'svelte';
  import { lastMark, type Trial } from '#lib/trial.svelte.ts';
  import Dialog from './Dialog.svelte';
  import Icon from './Icon.svelte';

  type Text = 'title' | 'text' | 'keep' | 'keeping' | 'back' | 'offline' | 'banner' | 'bannerBack' | 'other' | 'left' | 'read' | 'readOther';
  /** What is left of a change on trial, with the button that keeps it. `children`: how to test it. */
  let { trial, t, children }: { trial: Trial; t: (key: Text, params: { count: number }) => string; children?: Snippet } = $props();
  const text = (key: Text, count = trial.left) => t(key, { count });
  const mark = $derived(lastMark(trial.left));
</script>

{#snippet clock(size: string)}<span class="font-semibold tabular-nums {size}" aria-hidden="true">{text('left')}</span>{/snippet}
{#snippet keepButton()}
  <button type="button" class="btn btn-primary" aria-busy={trial.keeping} onclick={() => trial.keep()}><Icon name={trial.keeping ? 'loader' : 'check'} class={trial.keeping ? 'spin' : ''} />{trial.keeping ? text('keeping') : text('keep')}</button>
{/snippet}
{#snippet announcement()}<p class="sr-only" role="alert">{mark ? (trial.token ? text('read', mark) : text('readOther', mark)) : ''}</p>{/snippet}

{#if trial.running && trial.token && !trial.hidden}
  <Dialog title={text('title')} size="sm" onclose={() => (trial.hidden = true)}>
    <div class="grid gap-3">
      <div class="border border-warning p-3 text-center">
        {@render clock('text-[22px]')}
        <div class="mt-2 h-1.5 overflow-hidden rounded-sm bg-surface-3" aria-hidden="true"><div class="h-full bg-warning" style:width="{(trial.left / trial.seconds) * 100}%"></div></div>
      </div>
      <p class="text-[13px]">{text('text')}</p>
      {@render children?.()}
      {#if trial.offline}<p class="flex items-start gap-2 border border-danger px-3 py-2 text-[13px]" role="alert"><Icon name="circle-alert" class="mt-0.5 text-danger" />{text('offline')}</p>{/if}
      {@render announcement()}
    </div>
    {#snippet footer()}
      <button type="button" class="btn" onclick={() => (trial.hidden = true)}>{text('back')}</button>
      {@render keepButton()}
    {/snippet}
  </Dialog>
{:else if trial.running}
  <div class="flex flex-wrap items-center gap-x-4 gap-y-2 border border-warning bg-surface px-4 py-3 text-[13px]">
    <Icon name="timer" class="text-warning" />
    <p class="min-w-0 flex-1 basis-60">{@render clock('')} · {trial.token ? text('banner') : text('other')} {text('bannerBack')}</p>
    {#if trial.token}{@render keepButton()}{/if}
    {@render announcement()}
  </div>
{/if}
