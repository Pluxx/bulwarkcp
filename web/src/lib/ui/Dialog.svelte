<script lang="ts">
  import type { Snippet } from 'svelte';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from './Icon.svelte';
  import { fadeCopy } from './motion.ts';

  const t = messages('ui.dialog', { close: 'Close', discardTitle: 'Discard your changes?', discardBody: 'What you typed in “{title}” is not saved and would be lost.', discard: 'Discard changes', onceTitle: 'Close without copying?', onceBody: 'This is shown only once and cannot be called up again.', once: 'Close anyway' });
  type Props = {
    title: string;
    onclose: () => void;
    size?: 'sm' | 'md' | 'lg' | 'xl' | 'log';
    /** Wraps body and footer in a form, so Enter submits. */
    onsubmit?: (event: SubmitEvent) => void;
    /** While true the dialog cannot be closed. */
    busy?: boolean;
    /** Closes without a question although something was typed, for a password or a confirmation. */
    disposable?: boolean;
    /** The question before it closes over something marked with `data-untaken`, if the usual one doesn't fit. */
    untaken?: { title: string; body: string; action: string };
    children: Snippet;
    footer?: Snippet;
  };
  /** Open as long as it is rendered: `{#if open}<Dialog …>{/if}`. Focus returns to where it was. */
  let { title, onclose, size = 'md', onsubmit, busy = false, disposable = false, untaken = { title: t('onceTitle'), body: t('onceBody'), action: t('once') }, children, footer }: Props = $props();
  const id = $props.id();
  const width = { sm: 'max-w-md', md: 'max-w-xl', lg: 'max-w-3xl', xl: 'max-w-5xl', log: 'max-w-[68rem]' };

  /** Every field somebody typed in, with what it held before. */
  const before = new Map<HTMLInputElement | HTMLTextAreaElement, string>();
  let edited = false;
  const isText = (element: EventTarget | null): element is HTMLInputElement | HTMLTextAreaElement =>
    element instanceof HTMLTextAreaElement || (element instanceof HTMLInputElement && !['checkbox', 'radio', 'search', 'file'].includes(element.type));
  function remember({ target }: Event) {
    if (isText(target) && !before.has(target)) before.set(target, target.value);
  }
  /** Fields that are gone, for example after a successful step, no longer count. */
  const hasInput = (dialog: HTMLDialogElement) => !disposable && ((edited && dialog.querySelector('[contenteditable="true"]')) || [...before].some(([field, value]) => field.isConnected && field.value !== value));

  /** Escape and the × are easily hit by accident; the buttons of the dialog say what they do. */
  async function dismiss(dialog: HTMLDialogElement) {
    if (busy) return;
    const question = dialog.querySelector('[data-untaken]')
      ? { ...untaken, danger: true }
      : hasInput(dialog) && { title: t('discardTitle'), body: t('discardBody', { title }), action: t('discard'), danger: true };
    if (!question || (await confirmAction(question))) onclose();
  }
  /** Handled here, because a browser closes a dialog by itself when Escape is pressed again without a click in between. */
  function onkeydown(event: KeyboardEvent & { currentTarget: HTMLDialogElement }) {
    if (event.key !== 'Escape' || event.defaultPrevented || event.isComposing || event.currentTarget.querySelector(':popover-open')) return;
    event.preventDefault();
    event.stopPropagation();
    void dismiss(event.currentTarget);
  }

  function show(dialog: HTMLDialogElement) {
    const opener = document.activeElement;
    dialog.showModal();
    const body = dialog.querySelector('[data-body]');
    const target = body?.querySelector<HTMLElement>('[data-autofocus]') ?? body?.querySelector<HTMLElement>('input:not([type=hidden]):not(:disabled), select, textarea') ?? dialog.querySelector<HTMLElement>('[data-footer] button');
    // On a touch screen the keyboard would cover the dialog before anybody has read it.
    if (target && !target.matches('[data-autofocus]') && (isText(target) || target.matches('[type=search]')) && matchMedia('(pointer: coarse)').matches) dialog.querySelector('h2')?.focus();
    else target?.focus();
    let scrolled = 0;
    body?.addEventListener('scroll', () => (scrolled = body.scrollTop), { passive: true });
    return () => {
      dialog.close();
      fadeCopy(dialog, scrolled);
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus();
    };
  }
</script>

{#snippet content()}
  <div data-body class="min-h-0 flex-1 overflow-y-auto p-4">{@render children()}</div>
  {#if footer}<div data-footer class="flex flex-wrap justify-end gap-2 border-t border-border bg-surface-2 px-4 py-3">{@render footer()}</div>{/if}
{/snippet}

<dialog
  class="modal {width[size]}"
  aria-labelledby="{id}-title"
  {@attach show}
  {onkeydown}
  onfocusin={remember}
  oninput={({ target }) => (edited ||= target instanceof HTMLElement && target.isContentEditable)}
  oncancel={(event) => {
    event.preventDefault();
    void dismiss(event.currentTarget);
  }}
>
  <header class="flex min-h-12 items-center gap-2 border-b border-border ps-4 pe-2">
    <h2 id="{id}-title" tabindex="-1" class="min-w-0 flex-1 py-2 text-[15px] font-semibold break-words">{title}</h2>
    <button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('close')} disabled={busy} onclick={({ currentTarget }) => dismiss(currentTarget.closest('dialog')!)}><Icon name="x" /></button>
  </header>
  {#if onsubmit}
    <form class="flex min-h-0 flex-1 flex-col" novalidate {onsubmit}>{@render content()}</form>
  {:else}
    {@render content()}
  {/if}
</dialog>
