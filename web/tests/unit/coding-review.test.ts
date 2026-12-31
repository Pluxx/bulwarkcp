import { expect, it } from 'vitest';
import { bySeverity, firstChoice, keepsKey, listOf, messageRoom, placeOf, recipientOf, unpushed, withLead, type Finding } from '#lib/features/coding/review.ts';
import { translateAnswer } from '#lib/i18n/sentences.ts';

const finding = (severity: Finding['severity'], more: Partial<Finding> = {}): Finding => ({ file: 'a.php', line: 4, severity, problem: 'Wrong.', ...more });

it('puts serious findings first and keeps the order of equals', () => {
  const list = [finding('small'), finding('serious', { file: '1' }), finding('medium'), finding('serious', { file: '2' })];
  expect(bySeverity(list).map(({ severity, file }) => severity + file)).toEqual(['serious1', 'serious2', 'mediuma.php', 'smalla.php']);
});

it('names the place as far as it is known', () => {
  expect([placeOf(finding('small')), placeOf(finding('small', { line: 0 })), placeOf(finding('small', { file: '' }))]).toEqual(['a.php:4', 'a.php', '']);
});

it('lists whole findings only, each on a line of its own', () => {
  const list = [finding('small', { problem: 'One\n\n- two' }), finding('small', { file: '', problem: 'Three' })];
  expect(listOf(list)).toEqual({ text: '- a.php:4: One - two\n- Three', count: 2 });
  expect(listOf(list, 28)).toEqual({ text: '- a.php:4: One - two\n- Three', count: 2 });
  expect(listOf(list, 27)).toEqual({ text: '- a.php:4: One - two', count: 1 });
  expect(listOf(list, 5)).toEqual({ text: '', count: 0 });
  expect(withLead('x'.repeat(messageRoom()))).toHaveLength(5000);
});

it('knows whether something waits for a check', () => {
  const clean = { branch: 'main', upstream: 'origin/main', ahead: 0, behind: 0, empty: false, more: false, changes: [] };
  expect([clean, { ...clean, ahead: 1 }, { ...clean, changes: [{ path: 'a', kind: 'new' as const }] }, { ...clean, upstream: '' }, { ...clean, upstream: '', empty: true }].map(unpushed)).toEqual([false, true, true, true, false]);
});

it('keeps the words of a finding, which go to an agent', () => {
  const said = [finding('small', { problem: 'me@example.com is written here' })];
  expect(translateAnswer(structuredClone(said))).toEqual(said);
});

const choice = (tool: 'claude-code' | 'codex' | 'pi', installed: boolean, vendor = '') => ({ tool, name: tool, installed, untested: false, vendor, providers: [], models: [], budget: false });

it('starts with the agent in use, else Claude Code, else the first one', () => {
  const tools = [choice('codex', true), choice('claude-code', true), choice('pi', false)];
  const first = (enabled: boolean, tool: 'codex' | 'pi', list = tools) => firstChoice({ enabled, tool, tools: list })?.tool;
  expect([first(true, 'codex'), first(false, 'codex'), first(true, 'pi'), first(false, 'pi', [choice('claude-code', false), choice('codex', true)]), first(true, 'pi', [choice('pi', false)])])
    .toEqual(['codex', 'claude-code', 'claude-code', 'codex', undefined]);
});

it('hands a stored key to nobody else', () => {
  const stored = { enabled: true, tool: 'pi', provider: 'openai' } as const;
  expect([keepsKey(stored, 'pi', 'openai'), keepsKey(stored, 'pi', 'google'), keepsKey(stored, 'opencode', 'openai'), keepsKey({ ...stored, enabled: false }, 'pi', 'openai')]).toEqual([true, false, false, false]);
});

it('names who gets the code', () => {
  expect([recipientOf(choice('codex', true, 'OpenAI'), ''), recipientOf(choice('pi', true), 'openrouter')]).toMatchObject([{ name: 'OpenAI', keys: 'platform.openai.com/api-keys' }, { name: 'OpenRouter', passes: true }]);
});
