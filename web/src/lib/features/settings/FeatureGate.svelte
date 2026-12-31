<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import type { Snippet } from 'svelte';
  import { api, ok } from '#lib/api/client.ts';
  import type { FeatureName } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { onEvent } from '#lib/events/index.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { allowed, feature } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import type { IconName } from '#lib/ui/icons.ts';
  import Load from '#lib/ui/Load.svelte';

  const t = messages('settings.gate', {
    off: '{title} is switched off', cost: 'What it needs', installs: 'Installs', on: 'Switch on', started: 'Switching on…', free: 'While it is off it uses no memory.',
    others: 'An owner can switch it on under Settings, Features.',
  });
  /** The page of an optional feature or, while it is off, what it does, what it costs and the switch. */
  let { name, icon, inline = false, children }: { name: FeatureName; icon: IconName; /** One row inside a form. */ inline?: boolean; children?: Snippet } = $props();
  const off = $derived(!feature(name));
  const query = createQuery(() => ({ queryKey: keys.features, queryFn: () => ok(api.GET('/features')), enabled: off, select: (all) => all.find((item) => item.name === name) }));
  let started = $state(false);

  $effect(() =>
    onEvent('job', ({ data }) => {
      if (data.kind === 'feature.set' && (data.state === 'failed' || data.state === 'canceled')) started = false;
    }),
  );
  $effect(() => {
    if (!off) started = false;
  });
  async function switchOn() {
    started = true;
    // The page changes by itself: the finished job refreshes the session.
    if (!(await attempt(() => startJob(ok(api.PUT('/features/{name}', { params: { path: { name } }, body: { enabled: true } })))))) started = false;
  }
</script>

{#snippet button(classes: string)}
  <button type="button" class="btn {classes}" disabled={started} onclick={switchOn}><Icon name={started ? 'loader' : 'power'} class={started ? 'spin' : ''} />{started ? t('started') : t('on')}</button>
{/snippet}

{#snippet fact(sign: IconName, label: string, text: string)}
  <div class="grid grid-cols-[auto_1fr] gap-x-3.5 gap-y-1 py-4">
    <dt class="col-span-2 grid grid-cols-subgrid items-center font-medium"><Icon name={sign} class="text-muted" />{label}</dt>
    <dd class="col-start-2 leading-relaxed text-pretty text-muted">{text}</dd>
  </div>
{/snippet}

{#if !off}
  {@render children?.()}
{:else if inline}
  <div class="flex flex-wrap items-center gap-x-4 gap-y-2 rounded-lg border border-border bg-surface px-4 py-3">
    <p class="min-w-0 flex-1 basis-60 text-[13px]"><span class="font-medium">{t('off', { title: query.data?.title ?? name })}.</span> <span class="text-muted">{query.data?.cost} {#if !allowed('setFeature')}{t('others')}{/if}</span></p>
    {#if allowed('setFeature')}{@render button('btn-sm')}{/if}
  </div>
{:else}
  <div class="card">
    <Load {query} rows={3}>
      {#snippet children(item)}
        <EmptyState {icon} title={t('off', { title: item?.title ?? name })} text={item?.summary}>
          <div class="mt-3 grid w-full max-w-md gap-5">
            {#if item}
              <dl class="divide-y divide-border rounded-lg border border-border bg-surface-2 px-5 text-start text-[13px]">
                {@render fact('gauge', t('cost'), item.cost)}
                {#if item.needs.length}{@render fact('download', t('installs'), item.needs.join(', '))}{/if}
              </dl>
            {/if}
            {#if allowed('setFeature')}
              <div>{@render button('btn-primary')}</div>
            {/if}
            <p class="text-xs text-muted">{t('free')} {#if !allowed('setFeature')}{t('others')}{/if}</p>
          </div>
        </EmptyState>
      {/snippet}
    </Load>
  </div>
{/if}
