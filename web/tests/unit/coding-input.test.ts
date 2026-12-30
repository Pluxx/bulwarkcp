import { afterEach, describe, expect, test, vi } from 'vitest';
import { asPaste, loadPrompts, safeName, storePrompts, withPrompt } from '#lib/features/coding/input.ts';
import { Connection, type Line } from '#lib/features/sites/terminal/connection.ts';

afterEach(() => vi.unstubAllGlobals());

test('a file gets a name that needs no quotes', () => {
  expect(['Bild schön (1).PNG', '.env', '--rm -rf.txt', '日本', `${'a'.repeat(200)}.log`].map((name) => safeName(name, 'x1')))
    .toEqual(['Bild-schon-1--x1.PNG', 'env-x1', 'rm--rf-x1.txt', 'file-x1', `${'a'.repeat(80)}-x1.log`]);
});

test('a message cannot end its paste, and is typed where no paste is known', () => {
  const text = 'one\r\ntwo\n\tthree\u001b[201~\u0003\u009b';
  expect(asPaste(text, true)).toBe('\u001b[200~one\rtwo\r\tthree[201~\u001b[201~');
  expect(asPaste(text, false)).toBe('one\rtwo\r three[201~');
});

describe('saved prompts', () => {
  test('keeps the newest thirty, each once', () => {
    const many = Array.from({ length: 30 }, (_, i) => `p${i}`);
    expect(withPrompt(many, ' p5 ').slice(0, 2)).toEqual(['p5', 'p0']);
    expect(withPrompt(many, 'new')).toHaveLength(30);
    expect(withPrompt(['a'], '  ')).toEqual(['a']);
  });
  test('belong to one person', () => {
    const kept = new Map([['bcp.prompts', '["old"]']]);
    vi.stubGlobal('localStorage', { getItem: (key: string) => kept.get(key) ?? null, setItem: (key: string, value: string) => kept.set(key, value), removeItem: (key: string) => kept.delete(key) });
    expect([loadPrompts(1), loadPrompts(2)]).toEqual([['old'], []]);
    storePrompts(1, ['mine']);
    expect([loadPrompts(1), loadPrompts(2)]).toEqual([['mine'], []]);
  });
  test('works without storage and with a broken one', () => {
    const blocked = () => {
      throw new Error('blocked');
    };
    vi.stubGlobal('localStorage', { getItem: blocked, setItem: blocked });
    expect(loadPrompts(1)).toEqual([]);
    expect(() => storePrompts(1, ['a'])).not.toThrow();
    vi.stubGlobal('localStorage', { getItem: () => '{"a":1}', setItem: () => {}, removeItem: () => {} });
    expect(loadPrompts(1)).toEqual([]);
  });
});

test('Enter follows a message in a write of its own', async () => {
  const writes: unknown[] = [];
  const line = { open: async () => ({ id: 't' }), write: async (_: string, body: unknown) => void writes.push(body) } as unknown as Line;
  const connection = await Connection.open(line, { cols: 80, rows: 24 }, { output: async () => {}, failed: () => {} });
  connection.submit('hi');
  await vi.waitFor(() => expect(writes).toEqual([{ data: 'hi' }, { data: '\r' }]));
});
