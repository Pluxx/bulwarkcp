import type { Attachment } from 'svelte/attachments';

/**
 * Reports the width of an element, first at once and later in the frame after a change.
 * For layouts that depend on it: `bind:clientWidth` changes them inside the observer, which browsers report as a loop.
 */
export function widthOf(report: (width: number) => void): Attachment<HTMLElement> {
  return (element) => {
    let frame = 0;
    report(element.clientWidth);
    const observer = new ResizeObserver(() => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => report(element.clientWidth));
    });
    observer.observe(element);
    return () => {
      observer.disconnect();
      cancelAnimationFrame(frame);
    };
  };
}
