import type { ServerResponse } from 'node:http';
import type { components } from '../src/lib/api/schema.d.ts';
import { MockError, type Call, type Handler } from './handlers.ts';
import type { World } from './world.ts';

type S = components['schemas'];

/** A shell that knows "colours", "size", "mouse" (a program that uses the mouse and copies), "link", "raw" (takes pasted lines as typed) and "exit", and repeats everything else. */
type Shell = { line: string; size: string; site: number; name: string; opened: number; session: object; keep: boolean; past: string; out?: ServerResponse };
const shells = new Map<string, Shell>();
const PROMPT = '\x1b[1mshop\x1b[0m:~/current$ ';
const BRACKETED = '\x1b[?2004h';

function shellOf(id: string): Shell {
  const shell = shells.get(id);
  if (!shell) throw new MockError(404, 'not_found', 'This terminal is closed.');
  return shell;
}

export function streamTerminal({ params }: Call, response: ServerResponse): void {
  const shell = shellOf(params.terminal!);
  shell.out = response;
  shell.keep = false;
  response.on('close', () => {
    if (shell.out === response && !shell.keep) shells.delete(params.terminal!);
  });
  shell.past ||= BRACKETED + PROMPT;
  response.writeHead(200, { 'Content-Type': 'application/octet-stream', 'X-Replay': Buffer.byteLength(shell.past) });
  response.write(shell.past);
}

function run(shell: Shell): string {
  const line = shell.line.trim();
  shell.line = '';
  if (line === 'exit') {
    shell.out?.end('\r\n');
    return '';
  }
  const answer = line === 'size' ? shell.size : line === 'colours' ? '\x1b[33myellow \x1b[38;2;250;250;250mpale\x1b[0m' : line === 'raw' ? '\x1b[?2004lraw' : line === 'mouse' ? `\x1b[?1000h\x1b[?1006h\x1b]52;c;${Buffer.from('größe from a program').toString('base64')}\x07` : line === 'link' ? 'see https://example.com/a?b=1 or \x1b]8;;https://example.org/other\x1b\\this page\x1b]8;;\x1b\\' : line && `you typed: ${line}`;
  return `\r\n${answer}${answer && '\r\n'}${PROMPT}`;
}

export function openShell(world: World, site: number, name: string, { cols, rows }: S['TerminalSize']): string {
  const id = `t${world.id()}${Math.random().toString(36).slice(2)}`;
  shells.set(id, { line: '', size: `${cols}x${rows}`, site, name, opened: world.now(), session: world, keep: false, past: '' });
  return id;
}

export function typeInto(id: string, body: S['TerminalInput']): void {
  const shell = shellOf(id);
  if (body.keep !== undefined) shell.keep = body.keep;
  if (body.size) shell.size = `${body.size.cols}x${body.size.rows}`;
  let answer = '';
  for (const char of (body.data ?? '').replace(/\x1b\[D/g, '←').replace(/\x1b\[20[01]~/g, '')) {
    if (char === '\r') answer += run(shell);
    else if (char === '\x03') answer += (shell.line = '', `^C\r\n${PROMPT}`);
    else answer += (shell.line += char, char);
  }
  shell.past += answer;
  if (answer && !shell.out?.writableEnded) shell.out?.write(answer);
}

export const terminalHandlers = {
  openTerminal: ({ world, params, body }) => ({ id: openShell(world, Number(params.site_id), world.sites.find(({ id }) => id === Number(params.site_id))!.name, body) }),
  writeTerminal: ({ params, body }) => typeInto(params.terminal!, body),
  listTerminals: ({ world }) => [...shells].filter(([, shell]) => shell.keep && shell.session === world).map(([id, { site, name, opened }]) => ({ id, site_id: site, site: name, opened_at: opened })),
  endTerminal({ params }) {
    shellOf(params.terminal!).out?.end();
    shells.delete(params.terminal!);
  },
} satisfies Record<string, Handler>;
