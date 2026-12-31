import { expect, it } from 'vitest';
import { agentsIn, boardOf, branchFor, columnsOf, fetchLabel, foldersOf, hasRepository, holderOf, httpsLink, isTrello, isTrelloKey, isTrelloToken, issueNumber, overlap, placeOf, repositoryAt, repositoryOf, sourceName, trelloAsk, usualAgent, type Card } from '#lib/features/coding/board/board.ts';
import type { Console, Tool } from '#lib/features/coding/queries.ts';
import { translateAnswer } from '#lib/i18n/sentences.ts';

const card = (more: Partial<Card> = {}): Card => ({ id: 1, title: 'Fix it', tool: 'codex', folder: 'shop', state: 'started', version: 1, console_id: 7, link: '', hidden: false, cut: false, created_at: 1, started_at: 5, done_at: 0, ...more });
const console = (state: Console['state'], more: Partial<Console> = {}) => ({ id: 7, tool: 'codex', folder: 'shop', awake: state !== 'asleep', state, ...more }) as Console;

it('works out from its console where a started task stands', () => {
  const at = (...consoles: Console[]) => placeOf(card(), consoles);
  expect(at(console('working'))).toEqual({ column: 'working' });
  expect(at(console('waiting'))).toEqual({ column: 'waiting', reason: 'asks' });
  expect(at(console('idle'))).toEqual({ column: 'waiting', reason: 'quiet' });
  expect(at(console('asleep'))).toEqual({ column: 'waiting', reason: 'ended' });
  expect(at(console('working', { id: 8 }))).toEqual({ column: 'waiting', reason: 'ended' }); // its own was deleted
  expect(placeOf(card({ state: 'todo' }), [console('working')])).toEqual({ column: 'todo' });
  expect(placeOf(card({ state: 'done' }), [console('working')])).toEqual({ column: 'done' });
});

it('shows who asks first, then what waits longest, and what was finished last', () => {
  const cards = [card({ id: 1, started_at: 9 }), card({ id: 2, started_at: 4 }), card({ id: 3, state: 'done', done_at: 10 }), card({ id: 4, state: 'done', done_at: 20 }), card({ id: 6, state: 'todo' }), card({ id: 5, state: 'todo' })];
  const { todo, working, waiting, done } = columnsOf(cards, []);
  const asking = columnsOf([card({ id: 1, started_at: 1, console_id: 0 }), card({ id: 2, started_at: 9 })], [console('waiting')]);
  expect(asking.waiting.map((placed) => placed.card.id)).toEqual([2, 1]);
  expect([todo, working, waiting, done].map((column) => column.map((placed) => placed.card.id))).toEqual([[5, 6], [], [2, 1], [4, 3]]);
});

it('knows who has a folder, also from above and below', () => {
  expect([overlap('shop', 'shop'), overlap('shop', 'shop/api'), overlap('shop/api', 'shop'), overlap('.', 'shop'), overlap('shop', 'shop-2')]).toEqual([true, true, true, true, false]);
  expect(holderOf('shop/api', [card({ state: 'done' }), card({ id: 2 })])?.id).toBe(2);
  expect(holderOf('blog', [card()])).toBeUndefined();
  expect(agentsIn('shop', [console('idle'), console('asleep'), console('idle', { tool: 'shell' }), console('idle', { folder: 'blog' })])).toHaveLength(1);
});

it('finds the repository of a folder, the nearest one first', () => {
  const at = (folder: string, ...repositories: string[]) => repositoryAt(folder, repositories);
  expect([at('shop', '.', 'shop'), at('shop/theme/src', '.', 'shop', 'shop/theme'), at('shop/theme', 'shop'), at('blog', 'shop', '.'), at('.', '.', 'shop')]).toEqual(['shop', 'shop/theme', 'shop', '.', '.']);
  expect([at('shop-2', 'shop'), at('.', 'shop'), at('shop', 'shop/theme')]).toEqual([undefined, undefined, undefined]);
});

it('makes links of HTTPS addresses only', () => {
  expect(httpsLink('https://github.com/a/b/issues/1')).toBe('https://github.com/a/b/issues/1');
  for (const bad of ['javascript:alert(1)', 'http://github.com/a', 'data:text/html,x', '//github.com', '', 'https://github.com@evil.example/', 'https://']) expect(httpsLink(bad), bad).toBe('');
});

it('names issues and branches', () => {
  expect(['https://github.com/a/b/issues/128', 'https://gitlab.com/a/b/-/issues/7', 'https://gitlab.com/a/b/-/work_items/8', 'https://x.example/'].map(issueNumber)).toEqual(['128', '7', '8', '']);
  expect(branchFor({ id: 1, title: 'Größe ändern: „XL“!', link: '' })).toBe('grosse-andern-xl');
  expect(branchFor({ id: 1, title: 'Voucher', link: 'https://github.com/a/b/issues/128' })).toBe('issue-128-voucher');
  expect(branchFor({ id: 4, title: '検索', link: '' })).toBe('task-4');
  expect(branchFor({ id: 4, title: `${'a'.repeat(39)} b`, link: '' })).toBe('a'.repeat(39));
  expect(branchFor({ id: 4, title: 'Totals differ by one cent with two tax rates', link: '' })).toBe('totals-differ-by-one-cent-with-two-tax');
});

it('understands a pasted address of a repository', () => {
  expect(repositoryOf(' shop/website ')).toEqual({ project: 'shop/website' });
  expect(repositoryOf('https://github.com/shop/website/issues/4')).toEqual({ project: 'shop/website', server: 'github', host: 'github.com' });
  expect(repositoryOf('https://github.com/shop/website.git')).toMatchObject({ project: 'shop/website' });
  expect(repositoryOf('https://gitlab.com/group/sub/website/-/issues')).toEqual({ project: 'group/sub/website', server: 'gitlab', host: 'gitlab.com' });
  expect(repositoryOf('https://git.example.com/shop/website/')).toEqual({ project: 'shop/website', server: 'own-gitlab', host: 'git.example.com' });
  expect(repositoryOf('https://github.example.com/shop/website')).toMatchObject({ server: 'own-github' });
  expect(sourceName({ id: 1, kind: 'gitlab', host: 'git.example.com', project: 'a/b', folder: '.', has_key: false })).toBe('git.example.com: a/b');
});

it('offers every folder once, and an agent that is installed', () => {
  expect(foldersOf(['shop', '.'], ['blog', 'shop'], [''])).toEqual(['blog', 'shop', '.']);
  const tools = [{ id: 'shell', builtin: true, version: '' }, { id: 'pi', builtin: false, version: '' }, { id: 'codex', builtin: false, version: '1' }] as Tool[];
  expect([usualAgent(tools), usualAgent(tools, 'pi'), usualAgent(tools.slice(0, 2)), usualAgent([])]).toEqual(['codex', 'codex', 'pi', '']);
});

it('keeps the title of a task and of an issue, which are no sentences of the server', () => {
  const said = { cards: [card({ title: 'Ask me@example.com' })], issues: [{ title: 'Ask me@example.com', card_id: 0 }] };
  expect(translateAnswer(structuredClone(said))).toEqual(said);
});

it('reads the address of a Trello board and names what is loaded', () => {
  expect(repositoryOf('https://trello.com/b/AbCd1234/shop?filter=a')).toEqual({ project: 'AbCd1234', server: 'trello', host: 'trello.com' });
  expect(['https://trello.com/b/AbCd1234', ' AbCd1234 ', 'https://trello.com/c/AbCd1234/1', 'https://evil.example/trello.com/b/AbCd1234/'].map(boardOf)).toEqual(['AbCd1234', 'AbCd1234', 'https://trello.com/c/AbCd1234/1', 'https://evil.example/trello.com/b/AbCd1234/']);
  const [github, trello] = [{ id: 1, kind: 'github' as const, host: 'github.com', project: 'a/b', folder: '.', has_key: false }, { id: 2, kind: 'trello' as const, host: 'trello.com', project: 'AbCd1234', folder: '.', has_key: true }];
  expect(sourceName(trello)).toBe('Trello: AbCd1234');
  expect([[], [github], [trello], [github, trello]].map(fetchLabel)).toEqual(['Get issues', 'Get issues', 'Get cards', 'Get issues or cards']);
  expect([[], [trello], [trello, github]].map(hasRepository)).toEqual([false, false, true]);
  expect([isTrello('https://trello.com/c/AbCd1234'), isTrello('https://trello.com.evil.example/c/1'), isTrello('')]).toEqual([true, false, false]);
  expect(branchFor({ id: 1, title: 'Voucher', link: 'https://trello.com/c/AbCd1234' })).toBe('voucher');
});

it('asks Trello only for reading, with the key as data', () => {
  expect(['0123456789abcdef0123456789abcdef', 'short', 'with space 0123456789', 'a&scope=write0123456789'].map(isTrelloKey)).toEqual([true, false, false, false]);
  expect([isTrelloToken(`ATTA${'a'.repeat(72)}`), isTrelloToken('0123456789abcdef:0')]).toEqual([true, false]);
  const url = new URL(trelloAsk('k&scope=write'));
  expect(url.origin + url.pathname).toBe('https://trello.com/1/authorize');
  expect(Object.fromEntries(url.searchParams)).toEqual({ expiration: 'never', scope: 'read', response_type: 'token', name: 'BulwarkCP', key: 'k&scope=write' });
});
