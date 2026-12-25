/** Takes the drawing out of the server's SVG (`qrSVG` in internal/api/session.go), so no markup from an answer ever enters the page. */
export function readQr(svg: string): { size: number; path: string } {
  return {
    size: Number(/ viewBox="0 0 (\d+) /.exec(svg)?.[1]) || 0,
    path: [...svg.matchAll(/ d="([^"<>]*)"/g)].at(-1)?.[1] ?? '',
  };
}
