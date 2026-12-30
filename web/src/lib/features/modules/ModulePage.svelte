<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { tick } from 'svelte';
  import { api, ApiError, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import type { Stack } from '#lib/features/docker/stack.ts';
  import { onEvent } from '#lib/events/index.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { isOver, startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { errorText } from '#lib/toast.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import ModuleBlocks from './ModuleBlocks.svelte';
  import ModuleChange from './ModuleChange.svelte';
  import { isStopped, pageOptions, type Button, type Call, type Change } from './module.ts';

  const t = messages('modules.page', { back: 'Back to the start', working: 'Working…', loaded: 'New content loaded', retry: 'Try again', stopped: 'The stack has to run for this. The console of the app only answers then.', ask: 'Ask somebody who may start it.', start: 'Start stack', empty: 'The module shows nothing here', source: 'This page comes from the module “{name}”. Don’t enter passwords here.' });
  /** The page of a module for one stack. Give it a key per module. */
  let { stack, module }: { stack: Stack; module: NonNullable<Stack['modules']>[number] } = $props();
  let call = $state.raw<Call>({});
  const query = createQuery(() => pageOptions(stack.id, module.name, call));
  let pressed = $state.raw<Button>();
  let failed = $state.raw<{ error: unknown; button: Button; call: Call }>();
  let proposal = $state.raw<{ call: Call; change: Change; button: Button }>();
  let news = $state('');
  let region = $state<HTMLElement>();
  let trouble = $state<HTMLElement>();
  /** What the module refuses, it refuses again. */
  const worthRetry = (error: unknown) => !(error instanceof ApiError && error.code === 'module_refused');
  /** Only the answer to the last press counts. */
  let latest = 0;

  // What a job changed can be on the page, for example an installed plugin.
  $effect(() => onEvent('job', ({ data }) => {
    if (data.stack_id !== stack.id || !isOver(data.state)) return;
    if (data.state === 'done' && isStopped(failed?.error)) failed = undefined; // it was started meanwhile
    void queryClient.invalidateQueries({ queryKey: keys.stackModules.of(stack.id) });
  }));
  const start = () => attempt(() => startJob(ok(api.POST('/stacks/{id}/action', { params: { path: { id: stack.id } }, body: { action: 'start' } }))));

  async function show(next: Call) {
    latest++;
    pressed = failed = proposal = undefined;
    call = next;
    await tick();
    region?.focus();
    news = t('loaded');
  }
  async function press(button: Button, values: Record<string, string> = {}) {
    if (pressed) return;
    if (button.action === 'home') return await show({});
    await run(button, { action: button.action, args: { ...button.args, ...values } });
  }
  async function fail(error: unknown, button: Button, asked: Call) {
    failed = { error, button, call: asked };
    news = '';
    if (isStopped(error)) void queryClient.invalidateQueries({ queryKey: keys.stacks.one(stack.id) });
    await tick();
    trouble?.focus(); // the button can be far below it
  }
  async function run(button: Button, next: Call) {
    const mine = ++latest;
    pressed = button;
    failed = undefined;
    news = t('working');
    try {
      const { change } = await queryClient.fetchQuery({ ...pageOptions(stack.id, module.name, next), staleTime: 0 });
      if (mine !== latest) return;
      if (!change) return await show(next);
      proposal = { call: next, change, button };
      news = '';
    } catch (error) {
      if (mine !== latest) return;
      await fail(error, button, next);
    } finally {
      if (mine === latest) pressed = undefined;
    }
  }
</script>

{#if call.action}<button type="button" class="btn btn-sm justify-self-start" onclick={() => show({})}><Icon name="arrow-left" />{t('back')}</button>{/if}
<p class="sr-only" role="status">{news}</p>
{#if failed}
  {const { error, button, call: again } = $derived(failed)}
  <div class="rounded-lg" tabindex="-1" bind:this={trouble}><Notice type="error">
    {#if isStopped(error)}
      <p>{t('stopped')}{#if !allowed('controlStack')} {t('ask')}{/if}</p>
      {#if allowed('controlStack')}<button type="button" class="btn btn-sm mt-2" onclick={start}><Icon name="play" />{t('start')}</button>{/if}
    {:else}<p class="break-words">{errorText(error)}</p>{/if}
    {#if !isStopped(error) && worthRetry(error)}<button type="button" class="btn btn-sm mt-2" onclick={() => run(button, again)}><Icon name="refresh" />{t('retry')}</button>{/if}
  </Notice></div>
{/if}
<section class="grid grid-cols-[minmax(0,1fr)] gap-4 rounded-md" aria-label={module.title} tabindex="-1" bind:this={region}>
  <Load {query}>
    {#snippet children({ blocks = [] })}
      {#key call}<ModuleBlocks {blocks} {pressed} onpress={press} />{/key}
      {#if !blocks.length}<div class="card"><EmptyState icon="puzzle" title={t('empty')} /></div>{/if}
    {/snippet}
  </Load>
</section>
<p class="text-xs text-muted">{t('source', { name: module.title })}</p>
{#if proposal}
  {const { call: asked, change, button } = $derived(proposal)}
  <ModuleChange {stack} module={module.name} call={asked} {change} danger={button.danger} onclose={() => (proposal = undefined)} onpage={() => show(asked)} onstopped={(error) => {
    void fail(error, button, asked);
    proposal = undefined; // last, because button and call come from it
  }} />
{/if}
