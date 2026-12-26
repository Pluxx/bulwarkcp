/** The part of the page behind the keyboard on the screen, in px. */
export function hiddenHeight(inner: number, { height, offsetTop, scale }: Pick<VisualViewport, 'height' | 'offsetTop' | 'scale'>): number {
  // Zooming in makes the visible part smaller, too, and address bars move it by a few pixels.
  const hidden = scale > 1.01 ? 0 : Math.round(inner - height - offsetTop);
  return hidden > 80 ? hidden : 0;
}

/** Browsers lay the keyboard over the page: --keyboard lets the shell, dialogs and the terminal end above it. */
export function watchKeyboard(): (() => void) | undefined {
  const view = window.visualViewport;
  if (!view) return;
  let last = 0;
  const update = () => {
    const now = hiddenHeight(innerHeight, view);
    if (now === last) return;
    last = now;
    document.documentElement.style.setProperty('--keyboard', `${now}px`);
    const field = document.activeElement;
    if (now) (field?.closest('[data-keep-visible]') ?? field)?.scrollIntoView({ block: 'nearest' });
  };
  view.addEventListener('resize', update);
  return () => view.removeEventListener('resize', update);
}
