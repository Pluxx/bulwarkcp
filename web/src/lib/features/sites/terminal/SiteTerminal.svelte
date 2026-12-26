<script lang="ts">
  import { onDestroy, tick, untrack } from 'svelte';
  import { CancelledError } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirm, confirmAction, type Choice } from '#lib/confirm.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { theme } from '#lib/theme.svelte.ts';
  import { toast, toastError } from '#lib/toast.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import { guardLeave } from '../leave.ts';
  import { Connection } from './connection.ts';
  import { refreshKept, wanted, type KeptTerminal } from './kept.svelte.ts';
  import { withCtrl } from './cursor.ts';
  import type { Screen } from './xterm.ts';

  const t = messages('sites.terminal', {
    title: 'Terminal', text: 'A command line in the folder of this site. It runs as the site’s own user, never as root, and sees no other site.', suspended: 'The site is suspended. Resume it to open a terminal.', open: 'Open terminal', again: 'Open again', close: 'Close',
    label: 'Terminal of {site}', opening: 'Opening…', on: 'Open', off: 'Closed', copy: 'Copy', paste: 'Paste', copied: 'Copied', noCopy: 'The browser did not allow copying.', noPaste: 'The browser did not allow reading the clipboard. Press Ctrl+V instead.',
    reader: 'Screen reader', keys: 'Ctrl+C copies the selection, or stops a program when nothing is selected. Ctrl+V pastes. Ctrl+Shift+X leaves the terminal.',
    extra: 'Extra keys', up: 'Arrow up', down: 'Arrow down', left: 'Arrow left', right: 'Arrow right',
    linesTitle: 'Paste {n} lines?', lines: 'The program in the terminal runs each line at once.', leaveTitle: 'Close the terminal?', keepText: 'It can go on in the background, where you find it at the top right until you sign out. Ending it stops every program in it.', keep: 'Keep running', end: 'End terminal', kept: 'The terminal goes on in the background. You find it at the top right.',
  });
  const READER = 'bcp.terminal-reader';
  function storedReader() {
    try {
      return localStorage.getItem(READER) === 'on';
    } catch {
      return false; // storage is blocked
    }
  }
  let { site }: { site: Pick<Schemas['SiteSummary'], 'id' | 'domain' | 'state'> } = $props();
  let phase = $state<'none' | 'opening' | 'open' | 'closed'>('none');
  let host = $state<HTMLElement>();
  let copyButton = $state<HTMLButtonElement>();
  let selected = $state(false);
  /** Ctrl was tapped and holds for the next letter. */
  let ctrl = $state(false);
  const KEYS: { label: string; name?: 'up' | 'down' | 'left' | 'right'; run: () => void }[] = [
    { label: 'Esc', run: () => screen?.press('\u001b') },
    { label: 'Tab', run: () => screen?.press('\t') },
    { label: 'Ctrl+C', run: () => screen?.press('\u0003') },
    { label: '←', name: 'left', run: () => screen?.arrow('D') },
    { label: '↑', name: 'up', run: () => screen?.arrow('A') },
    { label: '↓', name: 'down', run: () => screen?.arrow('B') },
    { label: '→', name: 'right', run: () => screen?.arrow('C') },
    ...['/', '-', '|', '~'].map((label) => ({ label, run: () => screen?.press(label) })),
  ];
  function type(data: string) {
    connection?.type(ctrl ? withCtrl(data) : data);
    ctrl = false;
  }
  let reader = $state(storedReader());
  let screen: Screen | undefined;
  let connection: Connection | undefined;
  let gone = false;

  const question = () => ({ title: t('leaveTitle'), body: t('keepText'), action: t('keep'), other: t('end'), danger: false });
  guardLeave(() => (phase === 'open' ? t('keepText') : undefined), question(), settle);
  /** True when the page is free: the shell was put aside or may end. */
  async function settle(choice: Choice): Promise<boolean> {
    if (!choice) return false;
    if (choice === 'other' || !connection) return true;
    if (!(await attempt(() => connection!.putAside()))) return false;
    toast(t('kept'), { type: 'success' });
    void refreshKept();
    return true;
  }
  async function close() {
    if (!(await settle(await confirm.ask(question())))) return;
    shut();
    phase = 'none';
  }
  $effect(() => {
    if (phase !== 'opening' && wanted.current?.site_id === site.id) untrack(() => void resume());
  });
  async function resume() {
    const kept = wanted.take(site.id);
    if (!kept || (phase === 'open' && !(await settle(await confirm.ask(question()))))) return;
    await open(kept);
  }
  const shut = () => {
    connection?.close();
    screen?.destroy();
    screen = connection = undefined;
  };
  onDestroy(() => {
    gone = true;
    shut();
  });
  $effect(() => {
    void theme.current;
    untrack(() => screen?.colours());
  });

  const hold = (event: Event) => event.preventDefault();

  async function copy() {
    const text = screen?.selection();
    if (!text) return;
    try {
      await navigator.clipboard.writeText(text);
      toast(t('copied'), { type: 'success' });
    } catch {
      toast(t('noCopy'), { type: 'error' });
    }
    screen?.focus();
  }
  async function paste() {
    let text: string;
    try {
      text = await navigator.clipboard.readText();
    } catch {
      toast(t('noPaste'), { type: 'error' });
      screen?.focus();
      return;
    }
    await screen?.paste(text);
  }
  function setReader(on: boolean) {
    reader = on;
    try {
      localStorage.setItem(READER, on ? 'on' : 'off');
    } catch {
      // Then it holds until the page closes.
    }
    screen?.reader(on);
  }

  async function open(kept?: KeptTerminal) {
    shut();
    phase = 'opening';
    selected = ctrl = false;
    await tick();
    try {
      const { openScreen } = await import('./xterm.ts');
      const next = await openScreen(host!, {
        label: t('label', { site: site.domain }), describedBy: 'terminal-keys', reader,
        type, resize: () => connection?.resize(next.size()), selected: (any) => (selected = any), copy: () => void copy(), leave: () => copyButton?.focus(),
        confirmLines: (n) => confirmAction({ title: t('linesTitle', { n }), body: t('lines'), action: t('paste') }),
      });
      if (gone) return next.destroy();
      screen = next;
      const events = { output: next.write, failed: toastError };
      const opened = kept ? Connection.again(kept.site_id, kept.id, events) : await Connection.open(site.id, next.size(), events);
      if (gone) return; // the server ends a shell that nobody reads
      connection = opened;
      phase = 'open';
      next.focus();
      if (!kept) opened.resize(next.size()); // the window may have changed meanwhile
      await opened.read(() => {
        if (!kept) return;
        opened.redraw(next.size());
        void refreshKept();
      });
      if (kept) void refreshKept();
      if (connection === opened) phase = 'closed';
    } catch (error) {
      if (gone) return;
      shut();
      phase = 'none';
      if (!(error instanceof CancelledError)) toastError(error);
    }
  }
</script>

{#if phase === 'none'}
  <div class="card">
    <EmptyState icon="terminal" title={t('title')} text={site.state === 'suspended' ? t('suspended') : t('text')}>
      {#if site.state !== 'suspended'}<button type="button" class="btn btn-primary" onclick={() => open()}>{t('open')}</button>{/if}
    </EmptyState>
  </div>
{:else}
  <section class="card overflow-hidden" data-keep-visible aria-label={t('title')}>
    <div class="flex flex-wrap items-center gap-2 border-b border-border px-3 py-2">
      <span class="me-auto text-xs text-muted" role="status">{phase === 'opening' ? t('opening') : phase === 'open' ? t('on') : t('off')}</span>
      <label class="inline-flex min-h-6 items-center gap-2 text-[13px]"><input type="checkbox" checked={reader} onchange={(event) => setReader(event.currentTarget.checked)} />{t('reader')}</label>
      <button bind:this={copyButton} type="button" class="btn btn-sm" aria-disabled={!selected} onclick={copy}><Icon name="copy" /><span class="max-sm:sr-only">{t('copy')}</span></button>
      <button type="button" class="btn btn-sm" disabled={phase !== 'open'} onclick={paste}><Icon name="clipboard-paste" /><span class="max-sm:sr-only">{t('paste')}</span></button>
      {#if phase === 'closed'}<button type="button" class="btn btn-sm btn-primary" onclick={() => open()}>{t('again')}</button>
      {:else}<button type="button" class="btn btn-sm" disabled={phase !== 'open'} onclick={close}><Icon name="x" />{t('close')}</button>{/if}
    </div>
    <div bind:this={host} class="terminal-host"></div>
    {#if phase === 'open'}
      <!-- For touch screens. Holding on to the focus keeps the keyboard open. -->
      <div class="flex gap-1 overflow-x-auto border-t border-border p-1.5 pointer-fine:hidden" role="group" aria-label={t('extra')}>
        <button type="button" class="btn btn-sm shrink-0" aria-pressed={ctrl} onpointerdown={hold} onmousedown={hold} onclick={() => (ctrl = !ctrl)}>Ctrl</button>
        {#each KEYS as key (key.label)}<button type="button" class="btn btn-sm min-w-[40px] shrink-0" aria-label={key.name && t(key.name)} onpointerdown={hold} onmousedown={hold} onclick={key.run}>{key.label}</button>{/each}
      </div>
    {/if}
  </section>
  <p id="terminal-keys" class="text-xs text-subtle pointer-coarse:sr-only">{t('keys')}</p>
{/if}
