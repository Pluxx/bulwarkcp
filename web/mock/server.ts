/**
 * Fixture API for development and browser tests, driven by the OpenAPI file: it enforces x-role, x-reauth, x-feature and the CSRF
 * token like the real one. Everyone without a "mock" cookie shares one world. To start over, open for example
 *   /api/__mock?state=anonymous   (setup, anonymous, second_factor, enroll, full)
 *   /api/__mock?role=viewer&features=none&empty   (confirm=off: risky actions don't ask again; backups=two: ZIP files at two places;
 *   module=missing|unfit|broken|update: the LLM Module; logs=none|first|ok|critical|waiting|retry|failed: the last log check;
 *   scripts=none|unplanned|untargeted|changed|broken: modules, see modules.ts; drives=none|one|two: cloud drives, the second one signed out; apps=ready|broken|unplanned: apps in containers; players=0|3|200: with the one for players; care=rebuild,nokeys,…: see care.ts; vpn=none,here,…: see vpn.ts; board: the one of workspace 1 is on;
 *   attacks=found|loading|empty|partial: the attack map; loading refuses the first call)
 * Sign in with any password except "wrong" and the code 123456.
 */
import { readFileSync } from 'node:fs';
import type { IncomingMessage, ServerResponse } from 'node:http';
import { parse } from 'yaml';
import { problems, type Schema } from './contract.ts';
import { handlers, MockError, startJob, type Call } from './handlers.ts';
import { twoPlaces } from './backups.ts';
import { openBoard } from './board.ts';
import { answerAssistant } from './assistant.ts';
import { streamTerminal } from './terminal.ts';
import { valueAt } from './metrics.ts';
import { FEATURES, newWorld, type World } from './world.ts';

type Operation = { operationId: string; 'x-role': string; 'x-reauth'?: boolean; 'x-feature'?: string; 'x-customer'?: boolean; requestBody?: { content?: Record<string, { schema: Schema }> }; responses: Record<string, { content?: Record<string, { schema: Schema }> }> };
type Route = { method: string; pattern: RegExp; operation: Operation };

const spec = parse(readFileSync(new URL('../../spec/api/openapi.yaml', import.meta.url), 'utf8')) as { paths: Record<string, Record<string, Operation>>; components: { schemas: Record<string, Schema> } };
const RANK = ['public', 'user', 'viewer', 'developer', 'admin', 'owner'];

const routes: Route[] = Object.entries(spec.paths)
  .flatMap(([path, operations]) => Object.entries(operations).filter(([, op]) => op.operationId).map(([method, operation]) => ({
    method: method.toUpperCase(), operation, path, pattern: new RegExp(`^/api${path.replace(/\{(\w+)\}/g, '(?<$1>[^/]+)')}$`),
  })))
  // fixed paths before parameters: /agents/calls before /agents/{id}
  .sort((a, b) => a.path.split('{').length - b.path.split('{').length);

/** Smallest value that fits a schema, for operations nobody wrote a handler for. */
function example(schema: Schema): unknown {
  if (schema.$ref) return example(spec.components.schemas[schema.$ref.split('/').at(-1)!]!);
  if (schema.enum) return schema.enum[0];
  if (schema.properties) return Object.fromEntries(Object.entries(schema.properties).map(([key, value]) => [key, example(value)]));
  return { array: [], object: {}, string: '', boolean: false }[String(schema.type ?? 'object')] ?? 1;
}

const worlds = new Map<string, World>();
function worldOf(request: IncomingMessage): { key: string; world: World } {
  const key = /(?:^|; )mock=([^;]+)/.exec(request.headers.cookie ?? '')?.[1] ?? 'shared';
  const world = worlds.get(key) ?? newWorld({ features: process.env.MOCK_FEATURES === 'none' ? [] : FEATURES, apps: 'ready' });
  worlds.set(key, world);
  return { key, world };
}

async function readBody(request: IncomingMessage): Promise<unknown> {
  const chunks: Buffer[] = [];
  for await (const chunk of request) chunks.push(chunk as Buffer);
  const text = Buffer.concat(chunks).toString();
  return request.headers['content-type']?.includes('json') && text ? JSON.parse(text) : text;
}

/** Like alwaysConfirmed in internal/api/server.go. */
const ALWAYS_CONFIRMED = ['totpDisable', 'newRecoveryCodes', 'deletePasskey', 'createToken', 'inviteUser', 'updateUser', 'resetSecondFactor', 'openDrive', 'startDriveSignIn', 'setVpn', 'addVpnDevice', 'deleteVpnDevice'];

function check(world: World, request: IncomingMessage, { operationId, 'x-role': role, 'x-reauth': reauth, 'x-feature': feature, 'x-customer': customers }: Operation): void {
  const { state, csrf, reauthUntil } = world.session;
  const signedIn = state !== 'setup' && state !== 'anonymous';
  if (request.method !== 'GET' && signedIn && request.headers['x-csrf-token'] !== csrf) throw new MockError(403, 'csrf', 'The page is out of date. Reload it and try again.');
  if (role === 'public') return;
  // Like the server: without a second factor only the calls that add one work.
  const enrolling = state === 'enroll' && /totp|passkeys/.test(request.url!);
  if (state !== 'full' && !enrolling) throw new MockError(401, 'unauthenticated', 'Sign in first.');
  const { role: own } = world.user;
  if (own === 'customer' ? !customers : RANK.indexOf(role) > RANK.indexOf(own)) throw new MockError(403, 'forbidden', 'You are not allowed to do this.');
  if (feature && !world.features.has(feature as never)) throw new MockError(403, 'feature_off', 'This feature is switched off. An owner can switch it on under Settings, Features.');
  const asks = world.settings.confirm_actions !== false || ALWAYS_CONFIRMED.includes(operationId);
  if (reauth && asks && reauthUntil <= world.now()) throw new MockError(403, 'reauth_required', 'Confirm your identity to continue.');
}

function sendEvents(world: World, request: IncomingMessage, response: ServerResponse): void {
  response.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-store' });
  response.write('retry: 3000\n\n');
  let id = Date.now();
  const listener = (event: object) => response.write(`id: ${++id}\ndata: ${JSON.stringify(event)}\n\n`);
  world.listeners.add(listener);
  let sampled = 0;
  const timer = setInterval(() => {
    if (Date.now() > world.liveUntil) return;
    const at = world.now();
    if (at - sampled < world.liveEvery) return;
    sampled = at;
    // Like the server: one event for the server and one for every site, all with the same time.
    for (const site of [undefined, ...world.sites]) {
      const own = world.catalog.filter((m) => m.enabled && (site ? m.id.startsWith(`site.${site.name}.`) : !m.id.startsWith('site.')));
      if (own.length) listener({ type: 'metrics', site_id: site?.id ?? null, data: { at, values: Object.fromEntries(own.map((m) => [m.id, valueAt(m, at)])) } });
    }
  }, 1000);
  request.on('close', () => {
    clearInterval(timer);
    world.listeners.delete(listener);
  });
}

/** Fails the call, and with it the test. */
function hold(found: string[]): void {
  if (found.length) throw new Error(`Not like the spec: ${found.slice(0, 5).join('; ')}`);
}

/** Connect-style middleware for everything under /api. */
export function mockMiddleware() {
  return async (request: IncomingMessage, response: ServerResponse, next: () => void): Promise<void> => {
    const url = new URL(request.url ?? '/', 'http://mock');
    if (!url.pathname.startsWith('/api/')) return next();
    const json = (status: number, body: unknown) => response.writeHead(status, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' }).end(JSON.stringify(body));
    const { key, world } = worldOf(request);

    if (url.pathname === '/api/__mock') {
      const features = url.searchParams.get('features');
      const next = newWorld({
        state: (url.searchParams.get('state') ?? 'full') as 'full', role: (url.searchParams.get('role') ?? 'owner') as 'owner',
        features: features === null || features === 'all' ? FEATURES : (features.split(',').filter((f) => FEATURES.includes(f as never)) as typeof FEATURES),
        empty: url.searchParams.has('empty'), full: url.searchParams.has('full'),
        module: (url.searchParams.get('module') ?? 'ready') as 'ready', logs: (url.searchParams.get('logs') ?? 'found') as 'found', scripts: (url.searchParams.get('scripts') ?? 'ready') as 'ready',
        apps: (url.searchParams.get('apps') ?? undefined) as 'ready' | undefined,
        players: url.searchParams.has('players') ? Number(url.searchParams.get('players')) : undefined,
      });
      next.settings.confirm_actions = url.searchParams.get('confirm') !== 'off';
      next.drives = (url.searchParams.get('drives') ?? 'one') as 'one';
      next.care = url.searchParams.get('care') ?? '';
      next.vpn = url.searchParams.get('vpn') ?? '';
      if (next.care.split(',').includes('nofactor')) Object.assign(next.user, { totp: false, passkeys: 0 });
      if (url.searchParams.get('backups') === 'two') twoPlaces(next);
      next.attacks.state = (url.searchParams.get('attacks') ?? 'found') as 'found';
      if (url.searchParams.has('board')) openBoard(next, 1);
      worlds.set(key, next);
      response.writeHead(303, { Location: '/' }).end();
      return;
    }
    try {
      const route = routes.find(({ method, pattern }) => method === request.method && pattern.test(url.pathname));
      if (!route) throw new MockError(404, 'not_found', `The spec has no ${request.method} ${url.pathname}.`);
      const { operation } = route;
      check(world, request, operation);
      const call: Call = { world, params: Object.fromEntries(Object.entries(route.pattern.exec(url.pathname)?.groups ?? {}).map(([k, v]) => [k, decodeURIComponent(v)])), query: url.searchParams, body: await readBody(request) };
      const asked = operation.requestBody?.content?.['application/json']?.schema;
      if (asked && call.body !== '') hold(problems(spec.components.schemas, asked, call.body, `${operation.operationId} sends`));
      if (operation.operationId === 'streamEvents') return sendEvents(world, request, response);
      if (operation.operationId === 'streamTerminal' || operation.operationId === 'streamConsole') return streamTerminal(call, response);
      if (operation.operationId === 'askAssistant') return await answerAssistant(call, response);

      const status = Number(Object.keys(operation.responses).find((code) => code.startsWith('2')));
      const handler = handlers[operation.operationId as keyof typeof handlers];
      const schema = Object.values(operation.responses[status]?.content ?? {})[0]?.schema;
      const result = handler ? handler(call) : status === 202 ? startJob(world, operation.operationId, operation.operationId, { siteId: Number(call.params.site_id) || undefined }) : schema && example(schema);
      const promised = operation.responses[status]?.content?.['application/json']?.schema;
      if (promised) hold(problems(spec.components.schemas, promised, result, `${operation.operationId} answers`));
      if (status === 204) response.writeHead(204).end();
      else if (Buffer.isBuffer(result)) response.writeHead(200, { 'Content-Type': 'application/octet-stream', 'Content-Disposition': 'attachment', 'X-Content-Type-Options': 'nosniff', 'Content-Security-Policy': "default-src 'none'; sandbox" }).end(result) // like internal/api/files.go;
      else json(status, result);
    } catch (error) {
      if (error instanceof MockError) return void json(error.status, { code: error.code, message: error.message, ...(error.field && { field: error.field }) });
      console.error(error);
      json(500, { code: 'internal', message: 'The mock server failed.' });
    }
  };
}

/** For the test that compares the fixtures with the spec. */
export { spec };
