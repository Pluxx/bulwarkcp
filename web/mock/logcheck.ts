import type { components } from '../src/lib/api/schema.d.ts';
import { agreed, mayAsk, setConsent } from './ai.ts';
import { MockError, startJob, type Handler } from './handlers.ts';

type S = components['schemas'];
/** none: just switched on. first: no comparison yet. ok, critical, waiting, retry, failed: how the last one ended. */
export type LogState = 'found' | 'none' | 'first' | 'ok' | 'critical' | 'waiting' | 'retry' | 'failed';
const HOUR = 3600;

const count = (what: string, title: string, now: number, usual?: number, more: Partial<S['LogCount']> = {}): S['LogCount'] => ({ what, title, now, ...(usual !== undefined && { usual }), percent: what.endsWith('_percent'), verdict: 'ok', ...more });
const shop = { site_id: 1, site: 'shop' };
const blog = { site_id: 2, site: 'blog' };
const SSH = count('ssh_failed_sign_ins', 'Failed sign-ins over SSH', 14_812, 1240, { verdict: 'suspicious' });
const ERRORS = count('responses_5xx', 'Server errors (5xx)', 318, 12, { ...shop, verdict: 'suspicious' });
const HIDDEN = count('attack_hidden_files_ok', 'Attempts to read hidden files, answered with success', 7, 0, { ...blog, verdict: 'critical' });
const REST = [
  count('ssh_sources', 'Addresses that tried SSH', 214, 190), count('ssh_busiest_source_percent', 'Share of the busiest address on SSH', 43, 11), count('ssh_accepted_sign_ins', 'Sign-ins over SSH', 6, 4), count('ssh_root_sign_ins', 'Sign-ins as root over SSH', 0, 0),
  count('sudo_uses', 'Uses of sudo', 9, 12), count('sudo_refusals', 'Refused uses of sudo', 0, 0), count('panel_failed_sign_ins', 'Failed sign-ins to the panel', 2, 1), count('blocked_addresses', 'Newly blocked addresses', 37, 28),
  count('system_timer_changes', 'Changes of system timers', 0, 0), count('unit_failures', 'Failures of system services', 1, 0), count('out_of_memory_kills', 'Programs ended because memory ran out', 0, 0), count('panel_failed_jobs', 'Failed jobs', 1, 1), count('open_alerts', 'Open alerts', 3, 2),
  count('requests', 'Requests', 81_402, 78_990, shop), count('requests', 'Requests', 9120, 8800, blog), count('responses_4xx', 'Requests refused or not found (4xx)', 2210, 1900, shop), count('responses_4xx', 'Requests refused or not found (4xx)', 610, 540, blog),
  count('busiest_source_percent', 'Share of the busiest address', 12, 9, shop), count('attack_scanners', 'Requests of attack tools', 95, 120, shop), count('attack_login_guessing', 'Attempts to guess a login', 640, 700, blog), count('errors_php_fatal', 'Fatal PHP errors', 4, 3, blog), count('requests', 'Requests', 310, undefined, { site_id: 99, site: '' }),
];

export function newLogCheck(state: LogState, ai: boolean, now: number) {
  const settings: S['LogCheckSettings'] = { every: 'day', ai, provider: ai ? 'anthropic' : '', model: ai ? 'claude-haiku-5-5' : '', consent: false };
  if (state === 'none') return { settings: { ...settings, ai: false, provider: '', model: '' }, last: undefined, earlier: [], running: false, starts: [] as number[] };
  const first = state === 'first';
  const findings = state === 'critical' ? [HIDDEN, SSH, ERRORS] : state === 'ok' || first ? [] : [SSH, ERRORS];
  const quiet = (one: S['LogCount']): S['LogCount'] => ({ ...one, now: one.usual ?? one.now, verdict: 'ok' });
  const all = [...findings, ...(findings.length ? [] : [quiet(SSH), quiet(ERRORS)]), ...REST].map(({ usual, ...one }) => (first || usual === undefined ? one : { ...one, usual }));
  const verdict = state === 'critical' ? 'critical' as const : findings.length ? 'suspicious' as const : 'ok' as const;
  const ai_state = !ai || first ? 'off' as const : state === 'waiting' || state === 'retry' ? 'waiting' as const : state === 'failed' ? 'failed' as const : 'done' as const;
  const said = { provider: 'anthropic', model: 'claude-haiku-5-5', findings: [], message: '', tries: 1 };
  const answer: S['LogAi'] = {
    waiting: { ...said, tries: 0 }, retry: { ...said, tries: 1, message: 'The AI provider doesn\'t answer at the moment.', next_at: now + 1500 }, failed: { ...said, tries: 3, message: 'The AI provider doesn\'t answer at the moment.' },
  }[state as string] ?? {
    ...said, verdict, findings: findings.length ? [
      { note: 'Failed sign-ins are about twelve times as high as usual while the number of sources is nearly the same. One source makes up almost half of them, which points to a single persistent attacker.', counts: [SSH, REST[1]!] },
      { note: 'Server errors at site 1 rose sharply without more requests. This looks like a fault, not an attack.', counts: [ERRORS] },
    ] : [],
  };
  const result: S['LogCheckResult'] = { id: 40, at: now - 5 * HOUR, planned: true, hours: 24, verdict, rules: verdict, ai_state, truncated: state === 'critical' };
  const last: S['LogCheck'] = { result, days: first ? 1 : 24, counts: all, ...(ai_state !== 'off' && { ai: answer }) };
  const earlier = Array.from({ length: first ? 0 : 12 }, (_, i): S['LogCheckResult'] => ({ id: 39 - i, at: result.at - (i + 1) * 24 * HOUR, planned: true, hours: 24, verdict: i === 3 ? 'suspicious' : 'ok', rules: 'ok', ai_state: i === 6 ? 'failed' : ai ? 'done' : 'off', truncated: false }));
  return { settings, last: last as S['LogCheck'] | undefined, earlier, running: false, starts: [] as number[] };
}

export const logCheckHandlers = {
  getLogCheck({ world }): S['LogCheckPage'] {
    const { settings, last, earlier, running } = world.logCheck;
    const planned = [last?.result, ...earlier].find((one) => one?.planned);
    return {
      settings: { ...settings, consent: agreed(world, settings.provider, 'logcheck') }, ai_ready: settings.ai && settings.model !== '' && mayAsk(world, settings.provider, 'logcheck'), module: world.ai.state, running, next_at: planned ? planned.at + 24 * HOUR : world.now() - 1, ...(last && { last }), earlier,
      ai_sends: 'The AI of the log check gets only numbers, such as failed sign-ins and errors, with the number of hours and days. No line of a log, name, address or domain is sent; sites are called site 1, site 2.',
    };
  },
  runLogCheck({ world }) {
    const { logCheck } = world;
    if (logCheck.running) throw new MockError(409, 'busy', 'A log check is running already.');
    logCheck.starts = [...logCheck.starts.filter((at) => at > world.now() - 60), world.now()];
    if (logCheck.starts.length > 2) throw new MockError(429, 'too_many', 'Too many log checks at once. Wait a minute.');
    logCheck.running = true;
    return startJob(world, 'logs.check', 'Check the logs', {
      onDone() {
        const old = logCheck.last;
        const fresh = newLogCheck(old ? 'ok' : 'first', false, world.now()).last!;
        if (old) logCheck.earlier = [old.result, ...logCheck.earlier];
        logCheck.last = { ...fresh, result: { ...fresh.result, id: world.id(), at: world.now(), planned: false } };
        logCheck.running = false;
      },
    });
  },
  updateLogCheck({ world, body: { consent, ...body } }) {
    if (body.ai && !consent) throw new MockError(422, 'invalid', 'Confirm first that numbers are sent to this provider.', 'consent');
    setConsent(world, body.provider, 'logcheck', consent);
    Object.assign(world.logCheck.settings, body);
    world.emit('system', {});
  },
} satisfies Record<string, Handler>;
