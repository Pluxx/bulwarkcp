import type { components } from '../src/lib/api/schema.d.ts';
import { find, MockError, startJob, type Handler } from './handlers.ts';
import { DAY } from './shared.ts';
import type { World } from './world.ts';

type S = components['schemas'];
type Change = S['RevisionDetail']['changes'][number];
type Entry = Omit<S['Revision'], 'fields' | 'undoable' | 'undone'> & { changes: Change[]; undone?: boolean };
const RULE = '{"comment":"","enabled":true,"port":2222,"protocol":"tcp","sources":["198.51.100.0/24"]}';

export function newRevisions(now: number): Entry[] {
  const entry = (id: number, ago: number, kind: S['Revision']['kind'], object_id: number, name: string, changes: Change[], more: Partial<Entry> = {}): Entry => ({ id, at: now - ago, actor: 'owner@example.com', kind, object_id, name, changes, ...more });
  return [
    entry(9, 300, 'firewall', 0, '', [{ field: 'rules', before: RULE, after: `${RULE}\n{"comment":"Test","enabled":true,"port":8080,"protocol":"tcp","sources":[]}` }]),
    entry(8, 4000, 'site', 1, 'shop', [
      { field: 'php.memory_mb', before: '128', after: '256' }, { field: 'maintenance', before: 'true', after: 'false' }, { field: 'php.timezone', before: '', after: 'Europe/Berlin' },
      { field: 'snippet', before: 'location /old {\n    return 301 /new;\n}\n', after: 'location /old {\n    return 302 /new;\n}\nadd_header X-Shop "1";\n' }, { field: 'redirects', before: '', after: '{"code":301,"from":"/shop","to":"/new"}' },
    ], { site_id: 1 }),
    entry(7, DAY, 'cron', 2, 'Nightly report', [{ field: 'schedule', before: '*-*-* 01:00:00', after: '*-*-* 03:00:00' }], { site_id: 1, actor: 'dev@example.com' }),
    entry(6, 2 * DAY, 'site', 1, 'shop', [{ field: 'php.max_children', before: '10', after: '8', later: '5' }], { site_id: 1 }),
    entry(5, 3 * DAY, 'stack', 1, 'minecraft', [{ field: 'limits.memory_mb', before: '3072', after: '4096' }, { field: 'fields.RCON_PASSWORD', before: '[secret]', after: '[secret]' }, { field: 'compose', before: 'services:\n  server:\n    image: itzg/minecraft-server:2026.11\n', after: 'services:\n  server:\n    image: itzg/minecraft-server:2026.12\n' }]),
    entry(4, 5 * DAY, 'settings', 0, '', [{ field: 'report', before: 'daily', after: 'weekly' }, { field: 'http3', before: 'false', after: 'true' }, { field: 'some_new.setting', before: '1', after: '2' }], { undone: true }),
    entry(3, 9 * DAY, 'cron', 1, 'Queue', [], { site_id: 1, created: true }),
    entry(2, 12 * DAY, 'cron', 77, 'Old import', [{ field: 'command', before: 'php\nimport.php', after: '' }], { site_id: 2, deleted: true }),
  ];
}
const shown = ({ changes, undone = false, ...entry }: Entry): S['Revision'] => ({ ...entry, fields: entry.created || entry.deleted ? [] : changes.map(({ field }) => field), undoable: !undone && !entry.created, undone });
const visible = ({ sites }: World, { site_id: site }: Entry) => !site || sites.some(({ id }) => id === site);

export const historyHandlers = {
  listRevisions({ world, query }) {
    const [kind, site, object, before] = [query.get('kind'), Number(query.get('site_id')), Number(query.get('object_id')), Number(query.get('before'))];
    return world.revisions.filter((one) => visible(world, one) && (!kind || one.kind === kind) && (!site || one.site_id === site) && (!object || one.object_id === object) && (!before || one.id < before)).map(shown);
  },
  getRevision({ world, params }) {
    const entry = world.revisions.find(({ id }) => id === Number(params.id)) ?? world.revisions.at(-1)!; // the contract test asks for 1
    return { revision: { ...shown(entry), undoable: shown(entry).undoable && !entry.changes.some(({ later }) => later !== undefined) }, changes: entry.changes };
  },
  undoRevision({ world, params }): S['UndoResult'] {
    const entry = find(world.revisions, params.id);
    if (entry.undone) throw new MockError(409, 'conflict', 'This change was already undone.');
    // Somebody else changes the schedule of this one just before.
    if (entry.name === 'Nightly report' && !entry.changes[0]!.later) entry.changes[0]!.later = '*-*-* 05:00:00';
    if (entry.changes.some(({ later }) => later !== undefined)) throw new MockError(409, 'changed_since', 'These settings were changed again since.');
    entry.undone = true;
    world.revisions.unshift({ ...entry, id: world.id(), at: world.now(), actor: world.user.email, undone: false, changes: entry.changes.map(({ field, before, after }) => ({ field, before: after, after: before })) });
    if (entry.kind === 'firewall') {
      world.firewall.changed = true;
      return {};
    }
    return entry.kind === 'settings' ? {} : startJob(world, `${entry.kind}.apply`, `Apply the settings of ${entry.name}`, { siteId: entry.site_id, ...(entry.kind === 'stack' && { stackId: entry.object_id }) });
  },
} satisfies Record<string, Handler>;
