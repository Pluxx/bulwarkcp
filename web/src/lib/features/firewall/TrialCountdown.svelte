<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import { lastMark } from './rules.ts';
  import { trial } from './trial.svelte.ts';

  const t = messages('firewall.trial', {
    title: 'Does everything still work?', text: 'The new rules are active on trial. Open your sites and services in another tab or on another device. If you do nothing, the previous rules come back by themselves.',
    left: 'one second left|{count} seconds left', read: 'One second left to keep the new firewall rules|{count} seconds left to keep the new firewall rules', readOther: 'Firewall rules on trial: one second left|Firewall rules on trial: {count} seconds left',
    keep: 'Keep the new rules', keeping: 'Keeping…', back: 'Do not keep them', offline: 'The server does not answer. The panel keeps trying. If the new rules are the reason, wait: the previous ones come back when the time is over.',
    banner: 'New rules are on trial.', bannerBack: 'The previous ones come back when the time is over.', other: 'Somebody is trying new rules. Only the tab that applied them can keep them.',
  });
  const mark = $derived(lastMark(trial.left));
</script>

{#snippet clock(size: string)}<span class="font-semibold tabular-nums {size}" aria-hidden="true">{t('left', { count: trial.left })}</span>{/snippet}
{#snippet keepButton()}
  <button type="button" class="btn btn-primary" aria-busy={trial.keeping} onclick={() => trial.keep()}><Icon name={trial.keeping ? 'loader' : 'check'} class={trial.keeping ? 'spin' : ''} />{trial.keeping ? t('keeping') : t('keep')}</button>
{/snippet}
{#snippet announcement()}<p class="sr-only" role="alert">{mark ? (trial.token ? t('read', { count: mark }) : t('readOther', { count: mark })) : ''}</p>{/snippet}

{#if trial.running && trial.token && !trial.hidden}
  <Dialog title={t('title')} size="sm" onclose={() => (trial.hidden = true)}>
    <div class="grid gap-3">
      <div class="border border-warning p-3 text-center">
        {@render clock('text-[22px]')}
        <div class="mt-2 h-1.5 overflow-hidden rounded-sm bg-surface-3" aria-hidden="true"><div class="h-full bg-warning" style:width="{(trial.left / 60) * 100}%"></div></div>
      </div>
      <p class="text-[13px]">{t('text')}</p>
      {#if trial.offline}<p class="flex items-start gap-2 border border-danger px-3 py-2 text-[13px]" role="alert"><Icon name="circle-alert" class="mt-0.5 text-danger" />{t('offline')}</p>{/if}
      {@render announcement()}
    </div>
    {#snippet footer()}
      <button type="button" class="btn" onclick={() => (trial.hidden = true)}>{t('back')}</button>
      {@render keepButton()}
    {/snippet}
  </Dialog>
{:else if trial.running}
  <div class="flex flex-wrap items-center gap-x-4 gap-y-2 border border-warning bg-surface px-4 py-3 text-[13px]">
    <Icon name="timer" class="text-warning" />
    <p class="min-w-0 flex-1 basis-60">{@render clock('')} · {trial.token ? `${t('banner')} ${t('bannerBack')}` : `${t('other')} ${t('bannerBack')}`}</p>
    {#if trial.token}{@render keepButton()}{/if}
    {@render announcement()}
  </div>
{/if}
