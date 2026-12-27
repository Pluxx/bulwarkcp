import { flip } from 'svelte/animate';
import { cubicInOut, cubicOut } from 'svelte/easing';
import { slide, type TransitionConfig } from 'svelte/transition';
import { motion } from '../motion.svelte.ts';

/** Curves and times of the styles are in app.css. */
const LEAVE_MS = 300;
const MOVE_MS = 600;

const still = (): boolean => !motion.on;

/** Fades a copy of a dialog out that is gone already, so that nothing has to wait and it can open again at once. */
export function fadeCopy(dialog: HTMLDialogElement, scrolled = 0): void {
  if (still()) return;
  const copy = dialog.cloneNode(true) as HTMLDialogElement;
  copy.removeAttribute('open');
  copy.classList.add('is-leaving');
  copy.popover = 'manual'; // above the page like the dialog, but without blocking it
  copy.inert = true;
  copy.ariaHidden = 'true';
  copy.querySelectorAll('[id], [name]').forEach((element) => ['id', 'name'].forEach((name) => element.removeAttribute(name)));
  document.body.append(copy);
  copy.showPopover();
  copy.querySelector('[data-body]')?.scrollTo(0, scrolled);
  setTimeout(() => copy.remove(), LEAVE_MS);
}

/** Fades an element out towards x and y. */
export const leave = (_: Element, { x = 0, y = 0 }: { x?: number; y?: number } = {}): TransitionConfig => ({
  duration: still() ? 0 : LEAVE_MS,
  easing: cubicOut,
  css: (t, u) => `opacity: ${t}; transform: translate(${x * u}px, ${y * u}px)`,
});

/** Makes room for something that comes and closes the gap of what goes, so that the rest of the page glides instead of jumping. */
export function fold(node: Element): TransitionConfig {
  const { css } = slide(node, { duration: 1 });
  return { duration: still() ? 0 : 450, easing: cubicInOut, css: (t, u) => `${css!(t, u)}; opacity: ${t}` };
}

/** For `animate:` in a list: what stays moves up when something else goes. */
export const glide = (node: Element, from: { from: DOMRect; to: DOMRect }) => flip(node, from, { duration: still() ? 0 : MOVE_MS, easing: cubicOut });

/** Runs once the closing animation of a popover is over. */
export function afterClosing(panel: HTMLElement, done: () => void): void {
  void Promise.allSettled(panel.getAnimations().map(({ finished }) => finished)).then(() => {
    if (!panel.matches(':popover-open')) done();
  });
}

/** Lets a part of the page appear softly, also when only its content changes. */
export function arrive(node: HTMLElement): void {
  if (still()) return;
  node.animate({ opacity: [0, 1] }, { duration: 400, easing: 'cubic-bezier(.4, 0, .2, 1)' });
  node.animate({ translate: ['0 12px', '0 0'] }, { duration: MOVE_MS, easing: 'cubic-bezier(.3, 0, .1, 1)' });
}
