import type { components } from '../src/lib/api/schema.d.ts';
import type { ModuleAnswer } from './modules.ts';

type S = components['schemas'];
export type Players = ReturnType<typeof newPlayers>;

const LONG = 'W'.repeat(16); // the longest name that Minecraft allows
/** `count` players in every list. The words of strangers are as long and as strange as the server lets them through. */
export function newPlayers(count: number) {
  const names = (prefix: string) => Array.from({ length: count }, (_, i) => (i === 1 ? LONG : i ? `${prefix}_${i}` : prefix));
  return {
    online: names('Alex'), whitelist: names('Steve'), operators: names('Robin').slice(0, 20), whitelistOn: true,
    bans: names('Griefer').map((name, i) => ({ name, sure: i !== 2, reason: i === 0 ? '<b>Stole</b> {name} [link](https://evil.example)' : i === 1 ? 'x'.repeat(240) : 'Banned by an operator.' })),
    limits: names('Alex').map((name, i) => ({ name, minutes: 60 + i, played: Math.min(60 + i, i * 7) })),
    worlds: ['world', ...Array.from({ length: Math.min(count, 49) }, (_, i) => (i ? `world-${i}` : 'world-abcdefghijklmnopqrst-uvwxyz'))], world: 'world',
  };
}

export const button = (label: string, action: string, args: Record<string, string> = {}, more: Partial<S['ModuleButton']> = {}): S['ModuleButton'] => ({ label, action, args, ...more });
export const buttons = (...list: S['ModuleButton'][]): S['ModuleBlock'] => ({ kind: 'buttons', buttons: list });
const table = (caption: string, columns: string[], rows: S['ModuleRow'][], empty: string): S['ModuleBlock'] => ({ kind: 'table', caption, columns, ...(rows.length && { rows }), empty });
const text = (value: string): S['ModuleBlock'] => ({ kind: 'text', text: value });
const field = (name: string, label: string, value = ''): S['ModuleField'] => ({ name, label, type: 'text', value });
const tabs = (here: string) => buttons(...([['home', 'Players'], ['times', 'Playing time'], ['worlds', 'Worlds']] as const).map(([action, label]) => button(label, action, {}, { primary: action === here })));
const danger = { danger: true };

/** The pages and changes of modules/minecraft-players.star. `say` makes a change that only sends commands, `set` one that restarts. */
export function playersAnswer(players: Players, running: boolean, action: string | undefined, args: Record<string, string>, { say, set }: {
  say: (title: string, lines: string[], commands: string[], background?: boolean) => ModuleAnswer; set: (title: string, lines: string[]) => ModuleAnswer;
}): ModuleAnswer {
  const { player = '' } = args;
  switch (action) {
    case 'times':
      return { blocks: [
        tabs('times'),
        text('Every minute the panel looks who is playing. Only the minutes of today are kept.'),
        table('Limits', ['Player', 'Minutes a day', 'Today'], players.limits.map(({ name, minutes, played }) => ({ cells: [{ text: name }, { text: `${minutes} min.` }, { text: `${played} of ${minutes} min.` }], buttons: [button('Remove', 'unlimit', { player: name }, danger)] })), 'No limits'),
        { kind: 'form', fields: [field('player', 'Player (empty: everybody without a limit of their own)'), field('minutes', 'Minutes a day', '60')], buttons: [button('Set limit', 'limit', {}, { primary: true })] },
      ] };
    case 'unlimit':
      return say(`Remove the limit: ${player}`, [`${player} can play as long as they like. What was counted is deleted.`], [], players.limits.length > 1 ? undefined : false);
    case 'worlds':
      return { blocks: [
        tabs('worlds'),
        text('The server uses one world at a time. The others stay on the server as they are.'),
        table('Worlds', ['World', 'Last used with'], players.worlds.map((folder) => ({ cells: [{ text: folder.replace(/^world-/, ''), note: folder }, folder === players.world ? { text: 'Now', tone: 'success' } : { text: '1.21.8' }], buttons: folder === players.world ? [] : [button('Switch', 'world', { world: folder })] })), ''),
        { kind: 'form', fields: [field('name', 'Name (letters, digits and spaces)'), field('seed', 'Seed (empty: the name of the world)')], buttons: [button('Continue', 'world', {}, { primary: true })] },
      ] };
    case 'world':
      return set(`Switch to the world ${args.world}`, [`World: ${players.world} → ${args.world}`]);
  }
  if (!running && !action) return { blocks: [tabs('home'), { kind: 'notice', text: 'The server isn’t running. Start it to see and manage the players.' }] };
  switch (action) {
    case 'kick': return say(`Kick ${player}`, [`${player} is disconnected, but can join again at once.`], [`minecraft:kick ${player}`]);
    case 'ban': return say(`Ban ${player}`, [`${player} is disconnected and can’t join any more.`], [`minecraft:ban ${player}`]);
    case 'unban': return say(`Unban ${player}`, [`${player} can join again.`], [`minecraft:pardon ${player}`]);
    case 'whitelist_remove': return say(`Take ${player} off the whitelist`, [`${player} can’t join any more while the whitelist is on.`], [`minecraft:whitelist remove ${player}`]);
    case 'op_remove': return say(`${player} is no longer an operator`, [], [`minecraft:deop ${player}`]);
  }
  const named = (caption: string, list: string[], action: string, empty: string) => table(caption, ['Player'], list.map((name) => ({ cells: [{ text: name }], buttons: [button('Remove', action, { player: name }, danger)] })), empty);
  return { blocks: [
    tabs('home'),
    table(`Playing now: ${players.online.length}`, ['Player', 'Today'], players.online.map((name, i) => ({ cells: [{ text: name, ...(i === 1 && { note: 'Operator' }) }, { text: i % 2 ? '12 of 60 min.' : '' }], buttons: [button('Kick', 'kick', { player: name }), button('Ban', 'ban', { player: name }, danger)] })), 'Nobody is playing'),
    named('Whitelist: on', players.whitelist, 'whitelist_remove', 'No names yet'),
    named('Operators', players.operators, 'op_remove', 'No names known'),
    text('The server doesn’t tell who is an operator. This list has the names from the form of the app and those added here. Somebody who was made an operator inside the game is missing.'),
    table('Banned', ['Player', 'Reason'], players.bans.map(({ name, reason, sure }) => ({ cells: [{ text: name, ...(!sure && { note: 'The server runs names and reasons together, so this name may be wrong. Unban by name instead.' }) }, { text: reason }], buttons: sure ? [button('Unban', 'unban', { player: name })] : [] })), 'Nobody is banned'),
  ] };
}

/** What the console answered, for the result of the job. */
export function playersDone(players: Players, action: string | undefined, { player = '' }: Record<string, string>): string {
  const without = (list: string[]) => list.filter((name) => name !== player);
  if (action === 'kick' || action === 'ban') players.online = without(players.online);
  if (action === 'whitelist_remove') players.whitelist = without(players.whitelist);
  if (action === 'op_remove') players.operators = without(players.operators);
  if (action === 'unban') players.bans = players.bans.filter(({ name }) => name !== player);
  if (action === 'unlimit') players.limits = players.limits.filter(({ name }) => name !== player);
  return ({ kick: `Kicked ${player}: Kicked by an operator`, ban: `Banned ${player}: Banned by an operator.`, unban: `Unbanned ${player}`, whitelist_remove: `Removed ${player} from the whitelist` } as Record<string, string>)[action ?? ''] ?? '';
}
