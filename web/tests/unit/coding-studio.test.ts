import { expect, it } from 'vitest';
import { lacksModel, nameProblem, proposedTools } from '#lib/features/coding/helpers.ts';
import { groupsOf, isLive, targetOf, type StudioItem } from '#lib/features/coding/studio.ts';

const item = (more: Partial<StudioItem> = {}): StudioItem => ({ kind: 'card', state: 'waits', workspace_id: 3, workspace: 'demo', title: 'Fix it', tool: 'codex', folder: 'shop', card_id: 7, console_id: 9, since: 1, findings: 0, ...more });

it('groups by what needs a person, in the order of the server, without empty groups', () => {
  const all = (['waits', 'failed', 'ended', 'quiet', 'works', 'done'] as const).map((state) => item({ state }));
  expect(groupsOf(all).map(({ group, items }) => [group, items.map(({ state }) => state)])).toEqual([['waiting', ['waits', 'failed', 'ended', 'quiet']], ['working', ['works']], ['done', ['done']]]);
  expect(groupsOf([item({ state: 'done' })]).map(({ group }) => group)).toEqual(['done']);
  expect(groupsOf([])).toEqual([]);
});

it('looks again by itself only while something can change', () => {
  expect([[], [item({ state: 'done' })], [item({ state: 'ended' })], [item({ state: 'works' })], [item({ state: 'quiet' })]].map(isLive)).toEqual([false, false, false, true, true]);
});

it('leads to the task, the console or the project that was checked', () => {
  const to = (more: Partial<StudioItem>) => Object.values(targetOf(item(more)));
  expect(to({})).toEqual(['/coding/3/board?task=7', 'look']);
  expect(to({ state: 'done' })).toEqual(['/coding/3/board?task=7', 'look']);
  expect(to({ state: 'works' })).toEqual(['/coding/3?console=9', 'console']);
  expect(to({ kind: 'console', state: 'ended' })).toEqual(['/coding/3?console=9', 'console']);
  expect(to({ kind: 'review', state: 'done', findings: 2, folder: 'a b/c&d' })).toEqual(['/coding/3/changes?folder=a+b%2Fc%26d', 'findings']);
  expect(to({ kind: 'review', state: 'failed' })).toEqual(['/coding/3/changes?folder=shop', 'changes']);
});

it('checks the name of a helper as the server does', () => {
  expect(['review', 'a', 'second-opinion-2', 'a'.repeat(30)].map((name) => nameProblem(name, []))).toEqual([undefined, undefined, undefined, undefined]);
  expect(['', 'Review', '2nd', '-a', 'a b', 'a_b', 'é', 'a'.repeat(31)].map((name) => nameProblem(name, []))).toEqual(Array(8).fill('form'));
  expect(nameProblem('review', ['review'])).toBe('taken');
});

it('wants a company and a model from an agent that works with any', () => {
  const tools = [{ id: 'pi', any_model: true }, { id: 'codex', any_model: false }];
  const lacks = (tool: 'pi' | 'codex', model: string) => lacksModel(tools, { tool, model });
  expect([lacks('pi', ''), lacks('pi', 'flash'), lacks('pi', '/flash'), lacks('pi', 'deepseek/'), lacks('pi', 'deepseek/flash'), lacks('codex', '')]).toEqual([true, true, true, true, false, false]);
});

it('proposes two different agents, first those that are not at work there', () => {
  expect(proposedTools(['claude-code', 'codex', 'pi'], ['claude-code'])).toEqual(['codex', 'pi']);
  expect(proposedTools(['claude-code', 'codex'], ['claude-code', 'shell'])).toEqual(['codex', 'claude-code']);
  expect(proposedTools(['codex'], [])).toEqual(['codex', 'codex']);
  expect(proposedTools([], [])).toBeUndefined();
});
