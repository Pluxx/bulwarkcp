<script lang="ts">
  import { untrack } from 'svelte';
  import { useQueryClient } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { consoleLine } from '#lib/features/sites/terminal/connection.ts';
  import TerminalPanel from '#lib/features/sites/terminal/TerminalPanel.svelte';
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import State from '#lib/ui/State.svelte';
  import { consoleName, type Console, type Tool } from './queries.ts';

  const t = messages('coding.console', {
    label: 'Console {name}', awake: 'Awake', asleep: 'Asleep', memory: '{memory} of memory', open: 'Open', wake: 'Wake up', goesOn: 'The program goes on when you leave this page or close the browser.', sleeps: 'It uses no memory now. An agent takes up its last conversation, a shell starts anew.',
    sleep: 'Put to sleep', sleepTitle: 'Put this console to sleep?', sleepText: 'Its program and everything started in it end now. Files stay.', remove: 'Remove', removeTitle: 'Remove this console?', removeText: 'Its program ends. The files of the project stay, and so do the conversations of an agent.',
  });
  type Props = { console: Console; tools: Tool[]; /** Shows the terminal at once. */ opened?: boolean };
  let { console, tools, opened = false }: Props = $props();
  const client = useQueryClient();
  const name = $derived(consoleName(tools, console));
  const line = $derived(consoleLine(console.id));
  let shown = $state(untrack(() => opened));
  let phase = $state<'opening' | 'open' | 'closed'>('opening');
  const refresh = () => void client.invalidateQueries({ queryKey: keys.coding });
  // The program ended, or the console went to sleep.
  $effect(() => {
    if (shown && phase === 'closed') refresh();
  });
  const path = $derived({ params: { path: { id: console.id } } });
  async function sleep() {
    if (await confirmAction({ title: t('sleepTitle'), body: t('sleepText'), action: t('sleep') })) await attempt(() => ok(api.POST('/coding/consoles/{id}/sleep', path)));
  }
  async function remove() {
    if (await confirmAction({ title: t('removeTitle'), body: t('removeText'), action: t('remove'), danger: true })) await attempt(() => ok(api.DELETE('/coding/consoles/{id}', path)));
  }
  function close() {
    shown = false;
    refresh();
  }
</script>

<div class="flex flex-wrap items-center gap-2">
  <State state={console.awake ? 'running' : 'stopped'} label={console.awake ? t('awake') : t('asleep')} />
  {#if console.awake}<span class="text-xs text-muted tabular-nums">{t('memory', { memory: bytes(console.memory_mb * 1024 ** 2) })}</span>{/if}
  <div class="ms-auto flex flex-wrap gap-2">
    {#if console.awake}<button type="button" class="btn btn-sm" onclick={sleep}><Icon name="moon" />{t('sleep')}</button>{/if}
    <button type="button" class="btn btn-sm" onclick={remove}><Icon name="trash" />{t('remove')}</button>
  </div>
</div>
{#if shown}
  <TerminalPanel bind:phase title={name} label={t('label', { name })} {line} programsCopy onclose={close} />
{:else}
  <div class="card">
    <EmptyState icon="terminal" title={name} text={console.awake ? t('goesOn') : t('sleeps')}>
      <button type="button" class="btn btn-primary" onclick={() => (shown = true)}>{console.awake ? t('open') : t('wake')}</button>
    </EmptyState>
  </div>
{/if}
