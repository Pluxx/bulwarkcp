import { maskEmails } from '../mask.ts';

/**
 * The API speaks English. Its sentences are translated here, by the list in `sentences.json` that `task gen` collects from the Go code.
 * "{0}" stands for whatever the server puts in. Unknown texts stay as they are.
 */
type Template = { parts: string[]; text: string; fixed: number };

let exact = new Map<string, string>();
/** Templates by their first word; "" holds those that start with a value. */
let templates = new Map<string, Template[]>();

const firstWord = (text: string) => /^[^\s{]+(?=\s)/.exec(text)?.[0] ?? '';

/** The values between the parts of a template. No pattern, because a hostile text could make one try for minutes. */
function valuesOf(parts: string[], text: string): string[] | undefined {
  const last = parts.at(-1)!;
  if (!text.startsWith(parts[0]!) || !text.endsWith(last)) return undefined;
  const end = text.length - last.length;
  const values: string[] = [];
  let at = parts[0]!.length;
  for (const part of parts.slice(1, -1)) {
    const next = text.indexOf(part, at);
    if (next < 0) return undefined;
    values.push(text.slice(at, next));
    at = next + part.length;
  }
  return at <= end ? [...values, text.slice(at, end)] : undefined;
}

export function setServerTexts(texts: Record<string, string>): void {
  exact = new Map(Object.entries(texts));
  templates = new Map();
  for (const [english, text] of exact) {
    if (!/\{\d\}/.test(english)) continue;
    const parts = english.split(/\{\d\}/);
    const template = { parts, text, fixed: parts.join('').length };
    templates.set(firstWord(english), [...(templates.get(firstWord(english)) ?? []), template]);
  }
  for (const list of templates.values()) list.sort((a, b) => b.fixed - a.fixed); // the most exact one first
}

/** Sentences within sentences; a hostile text could nest them endlessly. */
const MAX_DEPTH = 4;

/** For people to read: without whole email addresses. `line` is quick enough for thousands of log lines: it skips templates that start with a value. */
export const serverText = (text: string, line = false): string => maskEmails(translate(text, line, 0));

function translate(text: string, line: boolean, depth: number): string {
  if (!exact.size || depth > MAX_DEPTH) return text;
  const found = lookUp(text, line, depth);
  if (found !== undefined || line || !text.includes(' ')) return found ?? text;
  // Errors in Go start with a small letter and have no full stop; the list holds them as sentences.
  const sentence = text[0]!.toUpperCase() + text.slice(1);
  return lookUp(sentence, false, depth) ?? (text.endsWith('.') ? text : (lookUp(`${sentence}.`, false, depth) ?? text));
}

function lookUp(text: string, line: boolean, depth: number): string | undefined {
  const whole = exact.get(text);
  if (whole !== undefined) return whole;
  const start = firstWord(text);
  for (const key of line || !start ? [start] : [start, '']) {
    for (const { parts, text: translated } of templates.get(key) ?? []) {
      const values = valuesOf(parts, text);
      // A value can be a sentence of the server itself.
      if (values) return translated.replace(/\{(\d)\}/g, (_, i: string) => translate(values[Number(i)] ?? '', false, depth + 1));
    }
  }
  return undefined;
}

/** Fields that hold sentences of the server. Names, contents and everything else that people write are not among them. */
const FIELDS = new Set(['title', 'detail', 'message', 'why', 'fix', 'help', 'chart_title', 'label', 'labels', 'option_labels', 'cost', 'summary', 'description', 'notes', 'reason', 'paused_reason', 'last_error', 'error', 'warnings', 'problem', 'result', 'notice', 'sends', 'ai_sends']);

/** Fields that name a person by the address of the account, next to other names. */
const PEOPLE = new Set(['actor', 'owner', 'target']);

/** Translates the sentences of an answer in place and hides the email addresses in what is only shown. */
export function translateAnswer<T>(data: T): T {
  walk(data);
  return data;
}

function walk(value: unknown): void {
  if (Array.isArray(value)) return value.forEach(walk);
  if (!value || typeof value !== 'object') return;
  const object = value as Record<string, unknown>;
  if ('href' in object) { // a search hit, which holds names
    for (const key of ['title', 'detail']) if (typeof object[key] === 'string') object[key] = maskEmails(object[key]);
    return;
  }
  for (const [key, inner] of Object.entries(object)) {
    if (key === 'args') continue; // of a module's button, which sends them back
    if (key === 'title' && 'sleep_minutes' in object) continue; // the name of a console, which its settings send back
    if (key === 'title' && ('console_id' in object || 'card_id' in object)) continue; // of a task, which its form sends back, and of an issue
    if (key === 'problem' && 'severity' in object) continue; // a finding of the reviewer: words of a model, sent on to an agent as they are
    if (PEOPLE.has(key) && typeof inner === 'string') object[key] = maskEmails(inner);
    else if (!FIELDS.has(key)) walk(inner);
    else if (typeof inner === 'string') object[key] = serverText(inner);
    else if (Array.isArray(inner)) object[key] = inner.map((item: unknown) => (typeof item === 'string' ? serverText(item) : (walk(item), item)));
    else walk(inner);
  }
}
