<script lang="ts">
  import { onDestroy, onMount, untrack, type Snippet } from 'svelte';
  import type { Attachment } from 'svelte/attachments';
  import { CancelledError } from '#lib/api/client.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { theme } from '#lib/theme.svelte.ts';
  import { toast, toastError } from '#lib/toast.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import { Connection, type Line } from './connection.ts';
  import { withCtrl } from './cursor.ts';
  import type { Screen } from './xterm.ts';

  const t = messages('terminal.panel', {
    opening: 'Opening…', on: 'Open', off: 'Closed', copy: 'Copy', paste: 'Paste', copied: 'Copied', noCopy: 'The browser did not allow copying.', noPaste: 'The browser did not allow reading the clipboard. Press Ctrl+V instead.', reader: 'Screen reader', keys: 'Ctrl+C copies the selection, or stops a program when nothing is selected. Ctrl+V pastes. Ctrl+Shift+X leaves the terminal.', extra: 'Extra keys', up: 'Arrow up', down: 'Arrow down', left: 'Arrow left', right: 'Arrow right', linesTitle: 'Paste {n} lines?', lines: 'The program in the terminal runs each line at once.', again: 'Open again', close: 'Close',
    mouse: 'A click opens a link. If a program uses the mouse itself, hold Shift to select text, on a Mac Option.', linkTitle: 'Open this address?', openLink: 'Open',
  });
  type Phase = 'opening' | 'open' | 'closed';
  const READER = 'bcp.terminal-reader';
  function storedReader() {
    try {
      return localStorage.getItem(READER) === 'on';
    } catch {
      return false; // storage is blocked
    }
  }
  type Props = {
    title: string;
    /** Names the screen for screen readers. */
    label: string;
    line: Line;
    /** One that goes on: its old output comes first. */
    kept?: string;
    phase?: Phase;
    /** Programs may copy to the clipboard, right after a key or click. */
    programsCopy?: boolean;
    onopened?: () => void;
    /** More buttons above the screen. */
    tools?: Snippet;
    /** Added to the whole panel, for example to take dropped files. */
    area?: Attachment<HTMLElement>;
    /** Without it, leaving is all that closing means. */
    onclose: () => void;
  };
  /** The screen of a terminal with its buttons. It connects as soon as it is there. */
  let { title, label, line, kept, phase = $bindable('opening'), programsCopy = false, onopened, tools, area, onclose }: Props = $props();
  let host = $state<HTMLElement>();
  let copyButton = $state<HTMLButtonElement>();
  let selected = $state(false);
  /** What a program wanted to copy and the browser refused: the button copies it. */
  let offered = $state('');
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

  /** The program goes on without this page. */
  export const putAside = () => connection?.putAside();
  /** Types for somebody, at the cursor. */
  export function send(text: string) {
    connection?.type(text);
    screen?.focus();
  }
  /** Types and then presses Enter, as two writes. */
  export const submit = (words: (bracketed: boolean) => string) => screen && connection?.submit(words(screen.bracketed()));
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
    const text = screen?.selection() || offered;
    if (!text) return;
    if (await toClipboard(text)) offered = '';
    screen?.focus();
  }
  async function toClipboard(text: string) {
    try {
      await navigator.clipboard.writeText(text);
      toast(t('copied'), { type: 'success' });
      return true;
    } catch {
      toast(t('noCopy'), { type: 'error' });
      return false;
    }
  }
  /** Only for a person who is at it: a program must not change the clipboard behind their back. */
  async function programCopies(text: string) {
    if (!document.hasFocus() || navigator.userActivation?.isActive === false) return;
    offered = (await toClipboard(text)) ? '' : text;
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

  async function open(old?: string) {
    shut();
    phase = 'opening';
    selected = ctrl = false;
    offered = '';
    try {
      const { openScreen } = await import('./xterm.ts');
      const next = await openScreen(host!, {
        label, describedBy: 'terminal-keys', reader,
        type, resize: () => connection?.resize(next.size()), selected: (any) => (selected = any), copy: () => void copy(), leave: () => copyButton?.focus(),
        confirmLines: (n) => confirmAction({ title: t('linesTitle', { n }), body: t('lines'), action: t('paste') }),
        confirmLink: (body) => confirmAction({ title: t('linkTitle'), body, action: t('openLink') }),
        programCopies: programsCopy ? (text) => void programCopies(text) : undefined,
      });
      if (gone) return next.destroy();
      screen = next;
      const events = { output: next.write, failed: toastError };
      const opened = old ? Connection.again(line, old, events) : await Connection.open(line, next.size(), events);
      if (gone) return; // the server ends a terminal that nobody reads
      connection = opened;
      phase = 'open';
      next.focus();
      if (old) await opened.read(() => (opened.redraw(next.size()), onopened?.()));
      else {
        opened.resize(next.size()); // the window may have changed meanwhile
        onopened?.();
        await opened.read();
      }
      if (connection === opened) phase = 'closed';
    } catch (error) {
      if (gone) return;
      shut();
      if (!(error instanceof CancelledError)) toastError(error);
      onclose();
    }
  }
  onMount(() => void open(kept));
</script>

<section class="card overflow-hidden" data-keep-visible aria-label={title} {@attach area}>
  <div class="flex flex-wrap items-center gap-2 border-b border-border px-3 py-2">
    <span class="me-auto text-xs text-muted" role="status">{phase === 'opening' ? t('opening') : phase === 'open' ? t('on') : t('off')}</span>
    <label class="inline-flex min-h-6 items-center gap-2 text-[13px]"><input type="checkbox" checked={reader} onchange={(event) => setReader(event.currentTarget.checked)} />{t('reader')}</label>
    {@render tools?.()}
    <button bind:this={copyButton} type="button" class="btn btn-sm" aria-disabled={!selected && !offered} onclick={copy}><Icon name="copy" /><span class="max-sm:sr-only">{t('copy')}</span></button>
    <button type="button" class="btn btn-sm" disabled={phase !== 'open'} onclick={paste}><Icon name="clipboard-paste" /><span class="max-sm:sr-only">{t('paste')}</span></button>
    {#if phase === 'closed'}<button type="button" class="btn btn-sm btn-primary" onclick={() => open()}>{t('again')}</button>
    {:else}<button type="button" class="btn btn-sm" disabled={phase !== 'open'} onclick={onclose}><Icon name="x" />{t('close')}</button>{/if}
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
<p id="terminal-keys" class="text-xs text-subtle pointer-coarse:sr-only">{t('keys')} {t('mouse')}</p>
