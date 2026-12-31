import type { Schemas } from '#lib/api/types.ts';
import { messages } from '#lib/i18n/index.ts';
import { isReady, type Console, type Tool } from '../queries.ts';

export type Card = Schemas['BoardCard'];
export type Source = Schemas['BoardSource'];
export const COLUMNS = ['todo', 'working', 'waiting', 'done'] as const;
export type Column = (typeof COLUMNS)[number];
/** Why a started task waits: its agent asks, went quiet, or its console sleeps or is gone. */
export type Reason = 'asks' | 'quiet' | 'ended';
export type Place = { column: Column; reason?: Reason };

/** The server stores no more than "started"; the rest is worked out from the console, so that no state can hang. */
export function placeOf({ state, console_id }: Card, consoles: readonly Console[]): Place {
  if (state !== 'started') return { column: state };
  switch (consoles.find(({ id }) => id === console_id)?.state) {
    case 'working': return { column: 'working' };
    case 'waiting': return { column: 'waiting', reason: 'asks' };
    case 'idle': return { column: 'waiting', reason: 'quiet' };
    default: return { column: 'waiting', reason: 'ended' };
  }
}

export type Placed = { card: Card; place: Place };
const age = ({ card }: Placed) => ({ todo: card.id, started: card.started_at, done: -card.done_at })[card.state];
const URGENCY = { asks: 0, quiet: 1, ended: 2 };
const urgency = ({ place: { reason } }: Placed) => (reason ? URGENCY[reason] : 0);
/** Who asks comes first, then what waits longest; of the finished ones the last. */
export function columnsOf(cards: readonly Card[], consoles: readonly Console[]): Record<Column, Placed[]> {
  const placed = cards.map((card) => ({ card, place: placeOf(card, consoles) })).toSorted((a, b) => urgency(a) - urgency(b) || age(a) - age(b));
  return Object.fromEntries(COLUMNS.map((column) => [column, placed.filter(({ place }) => place.column === column)])) as Record<Column, Placed[]>;
}

/** "." is the folder of all projects. */
export const overlap = (a: string, b: string) => a === b || a === '.' || b === '.' || a.startsWith(`${b}/`) || b.startsWith(`${a}/`);
/** The repository that Git uses in this folder: its own, or the nearest one above. */
export const repositoryAt = (folder: string, repositories: readonly string[]) =>
  repositories.filter((repository) => repository === folder || repository === '.' || folder.startsWith(`${repository}/`)).toSorted((a, b) => Number(a === '.') - Number(b === '.') || b.length - a.length)[0];
/** The started task that has this folder until it is finished or put back. */
export const holderOf = (folder: string, cards: readonly Card[]) => cards.find((card) => card.state === 'started' && overlap(card.folder, folder));
/** Agents that are awake there; a second one would change the same files. */
export const agentsIn = (folder: string, consoles: readonly Console[]) => consoles.filter((console) => console.awake && console.tool !== 'shell' && overlap(console.folder, folder));

/** The agent of the last task, or the first one that is installed. */
export function usualAgent(tools: readonly Tool[], last?: string): string {
  const agents = tools.filter(({ builtin }) => !builtin);
  return (agents.find((tool) => tool.id === last && isReady(tool)) ?? agents.find(isReady) ?? agents[0])?.id ?? '';
}

/** An address from the data as a link: only HTTPS, and nothing before the host that could pass for it. Empty: no link. */
export function httpsLink(address: string): string {
  const url = URL.parse(address);
  return url?.protocol === 'https:' && !url.username && !url.password ? url.href : '';
}
/** "128" of an issue's address. */
export const issueNumber = (link: string) => /\/(?:issues|work_items)\/(\d+)/.exec(link)?.[1] ?? '';

export const isTrello = (link: string) => URL.parse(link)?.host === 'trello.com';

/** Letters without their marks, so that "Größe ändern" becomes "grosse-andern". */
const slug = (text: string) => text.replaceAll('ß', 'ss').normalize('NFKD').replace(/\p{M}/gu, '').toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '');
const MAX_SLUG = 40;
/** Whole words, as far as they fit. */
const short = (name: string) => (name.length > MAX_SLUG ? name.slice(0, MAX_SLUG + 1).replace(/-[^-]*$/, '').slice(0, MAX_SLUG) : name);
/** A name for the branch of a task, such as "issue-128-voucher-field". */
export function branchFor({ id, title, link }: Pick<Card, 'id' | 'title' | 'link'>): string {
  const number = issueNumber(link);
  return [number && `issue-${number}`, short(slug(title))].filter(Boolean).join('-') || `task-${id}`;
}

export type Server = 'github' | 'gitlab' | 'trello' | 'own-github' | 'own-gitlab';
/** The short link of a Trello board, out of its address; other text stays as it is. */
export const boardOf = (text: string) => /^https?:\/\/(?:www\.)?trello\.com\/b\/([A-Za-z0-9]{8})(?:[/?#]|$)/i.exec(text.trim())?.[1] ?? text.trim();
/** What somebody pastes: "shop/website", or the address of a page of the repository, which also names the server. */
export function repositoryOf(text: string): { project: string; server?: Server; host?: string } {
  const typed = text.trim();
  const url = /^https?:\/\//i.test(typed) ? URL.parse(typed) : null;
  if (!url) return { project: typed };
  const host = url.host.replace(/^www\./, '');
  if (host === 'trello.com') return { project: boardOf(typed), server: 'trello', host };
  const github = host === 'github.com' || (host !== 'gitlab.com' && !url.pathname.includes('/-/') && host.includes('github'));
  const path = url.pathname.replace(/\/-\/.*$/, '').replace(/^\/|\/$/g, '').replace(/\.git$/, '');
  const project = github ? path.split('/').slice(0, 2).join('/') : path;
  const server = host === 'github.com' ? 'github' : host === 'gitlab.com' ? 'gitlab' : github ? 'own-github' : 'own-gitlab';
  return { project, server, host };
}
const NAMES = { github: 'GitHub', gitlab: 'GitLab', trello: 'Trello' };
/** Only a repository can have a pull request. */
export const hasRepository = (sources: readonly Source[]) => sources.some(({ kind }) => kind !== 'trello');

const t = messages('coding.board.fetch', { issues: 'Get issues', cards: 'Get cards', both: 'Get issues or cards' });
/** What the connected sources have. */
export const fetchLabel = (sources: readonly Pick<Source, 'kind'>[]) => t(!sources.some(({ kind }) => kind === 'trello') ? 'issues' : sources.every(({ kind }) => kind === 'trello') ? 'cards' : 'both');

/** Loosely, because Trello doesn't promise a form: enough to tell a key from a slip. */
export const isTrelloKey = (key: string) => /^[A-Za-z0-9_-]{16,100}$/.test(key);
export const isTrelloToken = (token: string) => /^[A-Za-z0-9_-]{16,400}$/.test(token);
/** Where Trello asks whether this key may read, and then shows the token. */
export const trelloAsk = (key: string) => `https://trello.com/1/authorize?${new URLSearchParams({ expiration: 'never', scope: 'read', response_type: 'token', name: 'BulwarkCP', key })}`;

/** "GitHub: shop/website", with the host of a server of one's own. */
export const sourceName = ({ kind, host, project }: Source) => `${host === `${kind}.com` ? NAMES[kind] : host}: ${project}`;

/** Folders to choose from: projects, consoles and earlier tasks; the one of everything comes last. */
export const foldersOf = (...lists: readonly (readonly string[])[]) => [...new Set(lists.flat().filter((folder) => folder && folder !== '.'))].toSorted((a, b) => a.localeCompare(b)).concat('.');
