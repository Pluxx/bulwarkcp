/**
 * The small part of Markdown that answers use. The result is data for components, never HTML: what isn't known,
 * such as images and tags, stays plain text.
 */
export type Inline = { kind: 'text' | 'code' | 'bold' | 'italic'; text: string } | { kind: 'link'; text: string; href: string };
export type Block =
  | { kind: 'paragraph' | 'heading'; inline: Inline[] }
  | { kind: 'code'; text: string }
  | { kind: 'list'; ordered: boolean; start: number; items: { inline: Inline[]; depth: number }[] };

const TOKEN = /`([^`]{1,2000})`|!\[[^\]]{0,300}\]\([^)\s]{0,2000}\)|\[([^\]]{1,300})\]\(([^)\s]{1,2000})\)|\*\*([^*]{1,2000})\*\*|\*([^*\s][^*]{0,2000})\*/g;

/** The full address of a web link, or nothing for anything else, such as javascript: or a path. */
function webAddress(href: string): string | undefined {
  if (!/^https?:\/\//i.test(href)) return undefined;
  try {
    return new URL(href).href;
  } catch {
    return undefined;
  }
}

export function parseInline(text: string): Inline[] {
  const out: Inline[] = [];
  let end = 0;
  const plain = (value: string) => {
    const last = out.at(-1);
    if (last?.kind === 'text') last.text += value;
    else if (value) out.push({ kind: 'text', text: value });
  };
  for (const match of text.matchAll(TOKEN)) {
    const [all, code, label, target, bold, italic] = match;
    plain(text.slice(end, match.index));
    end = match.index + all.length;
    const href = target && webAddress(target);
    if (code) out.push({ kind: 'code', text: code });
    else if (label && href) out.push({ kind: 'link', text: label, href });
    else if (bold) out.push({ kind: 'bold', text: bold });
    else if (italic) out.push({ kind: 'italic', text: italic });
    else plain(all);
  }
  plain(text.slice(end));
  return out;
}

export function parseMarkdown(source: string): Block[] {
  const lines = source.replace(/\r\n?/g, '\n').split('\n');
  const blocks: Block[] = [];
  let words: string[] = [];
  const flush = () => {
    if (words.length) blocks.push({ kind: 'paragraph', inline: parseInline(words.join('\n')) });
    words = [];
  };
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i]!;
    const fence = /^\s*(```+|~~~+)/.exec(line)?.[1];
    if (fence) {
      flush();
      const code: string[] = [];
      while (++i < lines.length && !lines[i]!.trim().startsWith(fence)) code.push(lines[i]!);
      blocks.push({ kind: 'code', text: code.join('\n') });
      continue;
    }
    if (/^\s*\|.*\|\s*$/.test(line)) {
      flush();
      const table = [line];
      while (/^\s*\|/.test(lines[i + 1] ?? '')) table.push(lines[++i]!);
      blocks.push({ kind: 'code', text: table.join('\n') });
      continue;
    }
    const heading = /^#{1,6}\s+(.*)$/.exec(line)?.[1];
    if (heading) {
      flush();
      blocks.push({ kind: 'heading', inline: parseInline(heading) });
      continue;
    }
    const item = /^(\s*)(?:[-*+]|(\d{1,9})[.)])\s+(.*)$/.exec(line);
    if (item) {
      flush();
      const [, space = '', digits, text = ''] = item;
      const depth = Math.min(Math.floor(space.length / 2), 3);
      const last = blocks.at(-1);
      const entry = { inline: parseInline(text), depth };
      if (last?.kind === 'list' && (last.ordered === (digits !== undefined) || depth > 0)) last.items.push(entry);
      else blocks.push({ kind: 'list', ordered: digits !== undefined, start: Number(digits ?? 1), items: [entry] });
      continue;
    }
    if (!line.trim() || /^\s*([-*_])(\s*\1){2,}\s*$/.test(line)) flush();
    else words.push(line.replace(/^\s*>\s?/, '').trim());
  }
  flush();
  return blocks;
}
