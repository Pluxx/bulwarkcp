const GAP = 4;
const EDGE = 8;

/** Puts a popover below its button, or above where more fits, and never past the window. */
function place(panel: HTMLElement, button: HTMLElement, align: 'start' | 'end'): void {
  const { style } = panel;
  style.maxWidth = `${innerWidth - 2 * EDGE}px`;
  style.maxHeight = ''; // else it is measured as small as it was
  const anchor = button.getBoundingClientRect();
  const { offsetWidth: width, offsetHeight: height } = panel;
  const left = align === 'start' ? anchor.left : anchor.right - width;
  const below = innerHeight - EDGE - anchor.bottom - GAP;
  const above = anchor.top - GAP - EDGE;
  const up = height > below && above > below;
  const top = up ? anchor.top - GAP - Math.min(height, above) : anchor.bottom + GAP;
  style.left = `${Math.max(EDGE, Math.min(left, innerWidth - width - EDGE))}px`;
  style.top = `${top}px`;
  style.transformOrigin = `${align === 'start' ? 'left' : 'right'} ${up ? 'bottom' : 'top'}`;
  style.maxHeight = `${up ? above : below}px`;
}

/** Places an open popover, again whenever something scrolls or its content or the window changes size. Returns the end of that. */
export function keepPlaced(panel: HTMLElement, button: HTMLElement, align: 'start' | 'end'): () => void {
  const update = () => place(panel, button, align);
  update();
  const sizes = new ResizeObserver(update);
  sizes.observe(panel);
  window.addEventListener('resize', update);
  const follow = ({ target }: Event) => panel.contains(target as Node) || update();
  window.addEventListener('scroll', follow, { capture: true, passive: true });
  return () => {
    sizes.disconnect();
    window.removeEventListener('resize', update);
    window.removeEventListener('scroll', follow, { capture: true });
  };
}
