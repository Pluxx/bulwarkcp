import type { ServerResponse } from 'node:http';
import type { components } from '../src/lib/api/schema.d.ts';
import { find, MockError, type Call, type Handler } from './handlers.ts';

type S = components['schemas'];
const ANSWER = [
  '## What I found\n\nPHP-FPM of **legacy** does not start, so nginx answers with `502`.\n\n1. The snippet has a setting that PHP does not know\n2. ',
  'I prepared a change that removes it\n\n```\npm = ondemand\n```\n\nMore about it: [the manual](https://www.php.net/manual/en/install.fpm.configuration.php). <img src=x onerror=alert(1)> ![x](https://evil.example/x.png)',
];

/** The assistant's stream: named events, words one after the other. Ask for "wait" to have time to stop it. */
export async function answerAssistant({ world, body }: Call, response: ServerResponse): Promise<void> {
  if (body.text.includes('error')) throw new MockError(429, 'rate_limited', 'Too many questions in a short time. Try again in a minute.');
  if (body.text.includes('budget')) throw new MockError(502, 'budget_used', "The token budget of this month is used up. An owner can raise it in the settings.");
  if (body.text.includes('full')) throw new MockError(502, 'conversation_full', 'This conversation is full. Start a new one.');
  let conversation = world.conversations.find((c) => c.id === body.conversation_id);
  if (!conversation) world.conversations.unshift((conversation = { id: world.id(), title: body.text.slice(0, 60), updated_at: world.now(), messages: [] }));
  response.writeHead(200, { 'Content-Type': 'text/event-stream' });
  let open = true;
  response.on('close', () => (open = false));
  const send = (event: string, data: object) => open && response.write(`event: ${event}\ndata: ${JSON.stringify(data)}\n\n`);
  send('start', { conversation_id: conversation.id });
  if (body.text.includes('wait')) {
    send('note', { text: 'Reading the log of the site' });
    await new Promise((resolve) => setTimeout(resolve, 1500));
  }
  send('tool', { name: 'get_site' });
  send('tool', { name: 'get_site_logs' });
  for (const word of ANSWER.join('').split(/(?<= )/)) {
    send('text', { text: word });
    await new Promise((resolve) => setTimeout(resolve, body.text.includes('wait') ? 400 : 10));
    if (!open) return;
  }
  send('change_set', { id: 1 });
  const messages: S['AiMessage'][] = [{ role: 'user', text: body.text }, { role: 'assistant', text: ANSWER.join(''), tools: ['get_site', 'get_site_logs'], change_set_ids: [1] }];
  conversation.messages!.push(...messages);
  send('done', { conversation_id: conversation.id });
  response.end();
}

export const assistantHandlers = {
  updateAiSettings({ world, body: { api_key, key_set: _, ...body } }) {
    if (body.enabled && !body.consent) throw new MockError(400, 'invalid', 'Consent is needed first.', 'consent');
    Object.assign(world.ai, body, api_key !== undefined && { key_set: api_key !== '' });
  },
  explainText: () => ({ text: 'nginx could not reach PHP: its socket does not exist, because **PHP-FPM is not running**.\n\nThe site answers with an error until this is fixed.\n\nLook at the PHP log of the site for the setting it complains about.' }),
  draftConfig({ body: { kind, text } }) {
    if (text.includes('impossible')) return { value: '', explanation: '', valid: false, problem: 'The rule is not allowed.' };
    const value = {
      cron: '*-*-* 04:30:00', nginx: 'add_header X-Robots-Tag "noindex";', compose: 'services:\n  web:\n    image: nginx:1.29\n',
      firewall: JSON.stringify({ port: 5432, port_end: 0, protocol: 'tcp', sources: ['203.0.113.7'], rate_per_minute: 0, comment: 'PostgreSQL for the office', enabled: true }),
      redirects: JSON.stringify([{ from: '/old', to: '/new', code: 301 }]),
    }[kind as S['AiDraftInput']['kind']];
    return { value, explanation: 'This does what you described.', valid: true, problem: '' };
  },
  diagnoseSite: ({ world, params }) => {
    const site = find(world.sites, params.site_id);
    return { name: site.name, state: site.state, last_error: site.last_error, hints: [], units: [], requests: 120, errors_4xx: 3, errors_5xx: 0, uptime: [], failed_jobs: [], app_log: ['ready'], error_log: [] };
  },
  readFileLines: () => ({ from: 1, total: 2, lines: ['<?php', 'phpinfo();'] }),
  checkConnect({ body }) {
    if (!body.client_id.startsWith('https://')) throw new MockError(400, 'invalid', 'The app did not say who it is.');
    return { name: 'Claude Code', host: 'app.example.com', returns_to: 'localhost', local: true };
  },
  connectAgent({ world, params, body }) {
    Object.assign(find(world.agents, params.id), { app: 'Claude Code', has_token: true });
    return { redirect: `${body.redirect_uri}?code=mock&state=${body.state}` };
  },
  disconnectAgent: ({ world, params }) => void Object.assign(find(world.agents, params.id), { app: undefined, has_token: false }),
  createAgent({ world, body }) {
    if (!body.policy.includes('allow:')) throw new MockError(400, 'invalid', 'The policy allows nothing: add "allow".', 'policy');
    const id = world.id();
    world.agents.push({ id, ...body, owner: world.user.email, paused: false, paused_reason: '', calls_24h: 0, created_at: world.now() });
    return { id };
  },
  updateAgent: ({ world, params, body }) => void Object.assign(find(world.agents, params.id), body),
  listToolCalls({ world, query }) {
    const before = Number(query.get('before') ?? Infinity);
    const tools = [['get_site_logs', '{"site":"shop"}', 'ok'], ['restart_site', '{"site":"shop"}', 'ok'], ['update_site', '{"site":"legacy","php_workers":10}', 'needs_approval'], ['drop_database', '{"database":"shop"}', 'denied']] as const;
    return Array.from({ length: 120 }, (_, i) => {
      const [tool, input, outcome] = tools[i % 4]!;
      return { id: 300 - i, agent: 'Ops agent', tool, input, outcome, session: 'b41f', at: world.now() - i * 400 };
    }).filter((call) => call.id < before && (!query.get('agent_id') || query.get('agent_id') === '1')).slice(0, 100);
  },
  decideChangeSet({ world, params, body }) {
    const change = find(world.changeSets, params.id);
    if (change.state !== 'pending') throw new MockError(409, 'conflict', 'This proposal has expired or was already decided.');
    if (body.digest !== change.digest) throw new MockError(409, 'changed', 'This isn\'t the change that was shown to you. Reload the page.');
    const word = world.sites.find((site) => site.id === change.site_id)?.name ?? change.tool;
    if (body.approve && change.tier === 'destructive' && body.confirm !== word) throw new MockError(400, 'invalid', `Type ${word} to confirm.`, 'confirm');
    return Object.assign(change, { state: body.approve ? 'applied' : 'rejected', comment: body.comment });
  },
} satisfies Record<string, Handler>;
