import type { components } from '../src/lib/api/schema.d.ts';
import { find, MockError, startJob, type Handler } from './handlers.ts';
import { DAY, perWorld } from './shared.ts';

type S = components['schemas'];

/** Slow queries, repair, images of stacks and known holes in WordPress. */
const { get: recordings } = perWorld(() => new Map<string, S['SlowQueries']>());
const { get: slowQueries } = perWorld((): S['SlowQuery'][] => [
  { database: 'shop', query: 'SELECT p.*, pm.meta_value FROM wp_posts p INNER JOIN wp_postmeta pm ON p.ID = pm.post_id WHERE pm.meta_key = ? AND p.post_type = ? AND p.post_status IN (?) ORDER BY pm.meta_value + ? DESC, p.post_date DESC LIMIT ?, ?', count: 1840, total_ms: 2_114_000, max_ms: 8420 },
  { database: 'blog', query: 'SELECT option_name, option_value FROM wp_options WHERE autoload = ?', count: 312, total_ms: 48_200, max_ms: 910 },
  { database: 'shop', query: 'UPDATE wp_wc_sessions SET expiry = ? WHERE session_key = ?', count: 9, total_ms: 5100, max_ms: 702 },
]);
const emptyRecording: S['SlowQueries'] = { queries: [], started: 0, until: 0 };

const FINDINGS: S['RepairFinding'][] = [
  { site_id: 0, site: '', area: 'service', name: 'fail2ban', problem: 'stopped', state: 'open' },
  { site_id: 0, site: '', area: 'file', name: '/etc/nginx/conf.d/bulwarkcp.conf', problem: 'changed', state: 'open' },
  { site_id: 1, site: 'shop', area: 'rights', name: '/srv/sites/shop/public/uploads', problem: 'wrong_rights', state: 'open' },
  { site_id: 7, site: 'legacy', area: 'database', name: 'legacy', problem: 'missing', state: 'by_hand' },
];
const { get: reportOf, set: setReport } = perWorld((world): S['RepairReport'] => (world.sites.length ? { checked_at: world.now() - 60, fixed: false, findings: FINDINGS } : { checked_at: 0, fixed: false, findings: [] }));

const { get: imagesOf } = perWorld((world) => new Map<number, S['StackImages']>([
  [1, { checked_at: world.now() - 5 * 3600, images: [{ image: 'itzg/minecraft-server:java25', state: 'newer' }, { image: 'itzg/mc-backup@sha256:6d1f0c3ab7e94d52c8f1b0a7e3d9465fb21c7a80e5d3f9b6417c2ea8d05b93f1', state: 'pinned' }] }],
]));

const HOLES: S['SiteHoles']['holes'] = [
  { package: 'contact-form-7', version: '6.1.1', fixed_in: '6.1.4', title: 'Contact Form 7 up to 6.1.3: upload of files without a check of their type', cve: 'CVE-2026-151201', link: 'https://www.wordfence.com/threat-intel/vulnerabilities/id/example', severity: 'high' },
  { package: 'old-gallery', version: '1.9', fixed_in: '', title: 'Old Gallery: stored cross-site scripting in a caption', cve: '', link: '', severity: 'medium' },
];
/** `care=nokey`: nobody has set the key yet. */
const { get: holesOf } = perWorld(({ care, now }) => {
  const keySet = !care.split(',').includes('nokey');
  return { enabled: keySet, keySet, checkedAt: keySet ? now() - 4 * 3600 : 0 };
});

export const dailyServerHandlers = {
  getSlowQueries: ({ world, query }) => recordings(world).get(query.get('engine') ?? 'mariadb') ?? { ...emptyRecording, needs_restart: query.get('engine') === 'postgresql' },
  setSlowQueries({ world, body }) {
    const { engine, minutes, slower_ms, restart } = body as S['SlowQueriesInput'];
    if (slower_ms < 10 || slower_ms > 60_000) throw new MockError(422, 'invalid', 'Enter 10 to 60,000 milliseconds.', 'slower_ms');
    if (engine === 'postgresql' && !recordings(world).has(engine) && !restart) throw new MockError(409, 'conflict', 'PostgreSQL has to restart once.');
    const before = recordings(world).get(engine) ?? emptyRecording;
    recordings(world).set(engine, minutes
      ? { queries: engine === 'mariadb' ? slowQueries(world).filter(({ max_ms }) => max_ms >= slower_ms) : [], started: world.now(), until: world.now() + minutes * 60 }
      : { ...before, until: 0 });
  },
  getRepair: ({ world }) => reportOf(world),
  startRepair: ({ world, body }) =>
    startJob(world, 'system.repair', body.fix ? 'Put right what differs' : 'Compare the server with the panel', {
      onDone: () => setReport(world, { checked_at: world.now(), fixed: body.fix, findings: FINDINGS.map((one) => (body.fix && one.state === 'open' ? { ...one, state: 'fixed' } : one)) }),
    }),
  getStackImages: ({ world, params }) => imagesOf(world).get(Number(params.id)) ?? { images: [], checked_at: 0 },
  checkStackImages({ world, params }) {
    const stack = find(world.stacks, params.id);
    const images = imagesOf(world).get(stack.id)?.images ?? [{ image: 'louislam/uptime-kuma:2', state: 'current' }];
    return startJob(world, 'stack.images', `Look for newer images of ${stack.name}`, { stackId: stack.id, onDone: () => imagesOf(world).set(stack.id, { images, checked_at: world.now() }) });
  },
  updateStackImages({ world, params }) {
    const stack = find(world.stacks, params.id);
    return startJob(world, 'stack.images.update', `Update the images of ${stack.name}`, { stackId: stack.id, onDone() {
      const images = (imagesOf(world).get(stack.id)?.images ?? []).map((one): S['StackImage'] => (one.state === 'newer' ? { ...one, state: 'current' } : one));
      imagesOf(world).set(stack.id, { images, checked_at: world.now() });
      world.emit('stack', { id: stack.id });
    } });
  },
  getWordPressHoles({ world }): S['WordPressHoles'] {
    const { enabled, keySet, checkedAt } = holesOf(world);
    return { notices: enabled && checkedAt ? [{ notice: 'Copyright 2012-2026 Defiant Inc.', license: 'Defiant grants you a license to use this information if you keep this notice.', link: 'https://www.wordfence.com/wordfence-intelligence-terms-and-conditions/' }, { notice: 'Copyright 1999-2026 The MITRE Corporation', license: '', link: '' }] : [], enabled, key_set: keySet, checked_at: checkedAt, sites: enabled && checkedAt ? [{ site_id: 2, name: 'blog', checked_at: checkedAt, packages: 14, holes: HOLES }, { site_id: 7, name: 'legacy', checked_at: checkedAt - DAY, packages: 6, holes: [] }] : [] };
  },
  setWordPressHoles({ world, body }) {
    const state = holesOf(world);
    if (body.key === 'wrong') throw new MockError(422, 'invalid', 'Wordfence did not accept this key.', 'key');
    if (body.enabled && !body.key && !state.keySet) throw new MockError(422, 'invalid', 'Enter the key.', 'key');
    Object.assign(state, { enabled: body.enabled, ...(body.key !== undefined && { keySet: body.key !== '' }) });
  },
  checkWordPressHoles: ({ world }) => startJob(world, 'security.wordpress', 'Look for known holes in WordPress', { onDone: () => void (holesOf(world).checkedAt = world.now()) }),
} satisfies Record<string, Handler>;
