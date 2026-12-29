import { keepPlaced } from './place.ts';

/** Short enough to feel immediate, long enough that the pointer can cross the page without a trail of tooltips. */
const DELAY = 120;
/** Time to move the pointer onto the tooltip, for example to copy its text. */
const GRACE = 120;
const TARGETS = '[data-tip], .btn-icon[aria-label]';

/** Attributes for an element with a tooltip that says more than its content. Icon buttons with an `aria-label` get theirs without this. */
export const tip = (text: string | undefined) => ({ 'data-tip': text || undefined, 'aria-description': text || undefined });

/** Nothing for an open menu, nor for text that can be read in full already. */
export function tipOf(element: HTMLElement): string {
  if (element.ariaExpanded === 'true') return '';
  const text = element.dataset['tip'] ?? element.ariaLabel ?? '';
  return element.textContent?.trim() === text.trim() && element.scrollWidth <= element.clientWidth ? '' : text;
}

/** One tooltip for the whole page, instead of the slow one that browsers show for `title`. Returns the end of that. */
export function watchTips(): () => void {
  const box = document.createElement('div');
  box.className = 'popover tip';
  box.popover = 'manual'; // above dialogs, and it closes no menu
  box.ariaHidden = 'true'; // it repeats the name or description of the element
  let target: HTMLElement | undefined;
  let timer = 0;
  let stop: (() => void) | undefined;

  function hide() {
    clearTimeout(timer);
    target = undefined;
    stop?.();
    stop = undefined;
    if (box.isConnected && box.matches(':popover-open')) box.hidePopover();
  }
  function show() {
    const text = target?.isConnected ? tipOf(target) : '';
    if (!target || !text) return hide();
    box.textContent = text;
    const parent = target.closest('dialog') ?? document.body; // a dialog makes everything outside of it unreachable
    if (box.parentNode !== parent) parent.append(box);
    box.showPopover();
    stop = keepPlaced(box, target, 'center');
  }
  function aim(next: EventTarget | null, delay: number) {
    const found = next instanceof Element ? next.closest<HTMLElement>(TARGETS) ?? undefined : undefined;
    if (found === target && found) return clearTimeout(stop ? timer : 0);
    const open = Boolean(stop);
    if (!found) {
      clearTimeout(timer);
      if (open) timer = window.setTimeout(hide, GRACE);
      else target = undefined;
      return;
    }
    hide();
    target = found;
    timer = window.setTimeout(show, open ? 0 : delay);
  }

  const over = ({ target: next, pointerType }: PointerEvent) => {
    if (pointerType === 'touch') return;
    if (next instanceof Node && box.contains(next)) clearTimeout(timer);
    else aim(next, DELAY);
  };
  const focus = ({ target: next }: FocusEvent) => next instanceof Element && next.matches(':focus-visible') && aim(next, 0);
  const blur = () => hide();
  const left = ({ relatedTarget }: PointerEvent) => relatedTarget || hide(); // out of the window
  const press = ({ target: next }: PointerEvent) => (next instanceof Node && box.contains(next)) || hide();
  const key = ({ key: name }: KeyboardEvent) => name === 'Escape' && hide();
  const events = [['pointerover', over], ['pointerout', left], ['pointerdown', press], ['focusin', focus], ['focusout', blur], ['keydown', key]] as [string, EventListener][];
  for (const [name, run] of events) document.addEventListener(name, run, { capture: true, passive: true });
  return () => {
    hide();
    box.remove();
    for (const [name, run] of events) document.removeEventListener(name, run, { capture: true });
  };
}
