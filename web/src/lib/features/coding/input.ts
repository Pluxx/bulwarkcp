/** What goes into a console from outside the keyboard. */

/** Only letters, digits, ".", "-" and "_", so that the path needs no quotes; `unique` keeps an earlier file of the same name. */
export function safeName(name: string, unique: string): string {
  const plain = name.normalize('NFKD').replace(/\p{M}/gu, '').replace(/[^A-Za-z0-9._-]+/g, '-').replace(/^[-.]+/, '');
  const dot = plain.lastIndexOf('.');
  const [stem, ending] = dot > 0 ? [plain.slice(0, dot), plain.slice(dot, dot + 16)] : [plain, ''];
  return `${stem.slice(0, 80) || 'file'}-${unique}${ending}`;
}

/**
 * The message as the program takes it: one bracketed paste if it asked for those, else as typed, line by line. Without other
 * control characters the text cannot end the paste and type commands.
 */
export function asPaste(text: string, bracketed: boolean): string {
  const clean = text.replace(/\r\n?/g, '\n').replace(/[^\P{Cc}\n\t]/gu, '');
  // Typed, a tab would ask the shell to complete.
  if (!bracketed) return clean.replaceAll('\t', ' ').replaceAll('\n', '\r');
  return `\u001b[200~${clean.replaceAll('\n', '\r')}\u001b[201~`;
}

const PROMPTS = 'bcp.prompts';
const MAX_PROMPTS = 30;

/** The newest first; one that is saved again moves to the top. */
export function withPrompt(list: readonly string[], text: string): string[] {
  const prompt = text.trim();
  return prompt ? [prompt, ...list.filter((one) => one !== prompt)].slice(0, MAX_PROMPTS) : [...list];
}

export function loadPrompts(): string[] {
  try {
    const list: unknown = JSON.parse(localStorage.getItem(PROMPTS) ?? '[]');
    return Array.isArray(list) ? list.filter((one) => typeof one === 'string').slice(0, MAX_PROMPTS) : [];
  } catch {
    return []; // storage is blocked or holds something else
  }
}

export function storePrompts(list: readonly string[]): void {
  try {
    localStorage.setItem(PROMPTS, JSON.stringify(list));
  } catch {
    // Then they hold until the page closes.
  }
}
