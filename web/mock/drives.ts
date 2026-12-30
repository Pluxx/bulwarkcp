import type { components } from '../src/lib/api/schema.d.ts';
import { treeOf } from './coding.ts';
import { drop, find, MockError, startJob, type Call, type Handler } from './handlers.ts';
import { DAY, MIB, perWorld } from './shared.ts';
import { partsOf } from './sites.ts';

type S = components['schemas'];
type Entry = S['DriveEntry'];

const { get: stateOf } = perWorld((world) => {
  const now = world.now();
  const drives: S['Drive'][] = [
    { id: 1, name: 'Private', kind: 'gdrive', account: 'me@example.com', open: false, signed_out: false, created_at: now - 20 * DAY, used_at: now - 2 * DAY },
    { id: 2, name: 'Work', kind: 'onedrive', account: 'Alex Example', open: false, signed_out: true, created_at: now - 80 * DAY, used_at: now - 30 * DAY },
  ];
  return {
    drives: drives.slice(0, { none: 0, one: 1, two: 2 }[world.drives]),
    others: [{ id: 77, email: 'dev@example.com', kind: 'onedrive', created_at: now - 9 * DAY, used_at: now - DAY }] as S['DriveOfPerson'][],
    signIn: undefined as (S['DriveSignInInput'] & { state: string }) | undefined,
  };
});

const entry = (name: string, size: number, more: Partial<Entry> = {}): Entry => ({ name, name_here: name, dir: false, size, modified: 1_798_000_000 - size % 900_000, runs: false, steers_agents: false, ...more });
const folder = (name: string) => entry(name, 0, { dir: true });
const FOLDERS: Record<string, S['DriveFiles']> = {
  '.': { truncated: false, twice: 0, entries: [folder('Empty'), folder('Photos of the summer party'), folder('website'), entry('contact.php', 2_140, { runs: true }), entry('Offer for the new shop.docx', -1), entry('README.md', 4_096), entry('logo.svg', 18_211), entry('AGENTS.md', 900, { steers_agents: true })] },
  Empty: { truncated: false, twice: 0, entries: [] },
  'Photos of the summer party': { truncated: true, twice: 2, entries: Array.from({ length: 240 }, (_, i) => entry(`IMG_${String(i + 1).padStart(4, '0')}.jpg`, 3 * MIB + i * 7919)) },
  website: { truncated: false, twice: 0, entries: [folder('img'), entry('.htaccess', 310, { runs: true }), entry('index.html', 5_120)] },
  'website/img': { truncated: false, twice: 0, entries: [entry('hero.webp', 212_004)] },
};

function openOne({ world, params }: Call): S['Drive'] {
  const drive = find(stateOf(world).drives, params.id);
  if (!drive.open) throw new MockError(409, 'drive_closed', 'Open the drive first.');
  return drive;
}
function folderAt(path: string): S['DriveFiles'] {
  const found = FOLDERS[path];
  if (!found) throw new MockError(404, 'not_found', 'This folder does not exist.');
  return found;
}

export const driveHandlers = {
  listDrives: ({ world }) => stateOf(world).drives,
  listAllDrives: ({ world }): S['DriveOfPerson'][] => [...stateOf(world).drives.map(({ id, kind, created_at, used_at }) => ({ id, email: world.user.email, kind, created_at, used_at })), ...stateOf(world).others],
  startDriveSignIn({ world, body }): S['CloudSignIn'] {
    const state = stateOf(world);
    const kind = body.drive_id ? find(state.drives, body.drive_id).kind : body.kind;
    if (!body.drive_id && (!body.client_id || !body.client_secret)) throw new MockError(400, 'invalid', 'Enter the client ID of your app.', 'client_id');
    const secret = `s${world.id()}`;
    state.signIn = { ...body, kind, state: secret };
    const [host, redirect] = kind === 'gdrive' ? ['https://accounts.google.com/o/oauth2/v2/auth', 'http://127.0.0.1:53682/'] : ['https://login.microsoftonline.com/common/oauth2/v2.0/authorize', 'http://localhost:53682/'];
    return { url: `${host}?state=${secret}`, redirect_uri: redirect!, expires_at: world.now() + 900 };
  },
  finishDriveSignIn({ world, body }): S['Drive'] {
    const state = stateOf(world);
    const wait = state.signIn;
    if (!wait || !URL.canParse(body.address) || new URL(body.address).searchParams.get('state') !== wait.state) throw new MockError(400, 'invalid', 'This sign-in is over, or another browser started it. Start again.', 'address');
    state.signIn = undefined;
    if (wait.drive_id) return Object.assign(find(state.drives, wait.drive_id), { signed_out: false });
    const drive: S['Drive'] = { id: world.id(), name: wait.name!, kind: wait.kind!, account: 'me@example.com', open: false, signed_out: false, created_at: world.now(), used_at: 0 };
    state.drives.push(drive);
    return drive;
  },
  deleteDrive({ world, params }) {
    const { drives, others } = stateOf(world);
    if (world.user.role === 'owner' && others.some(({ id }) => id === Number(params.id))) return drop(others, params.id);
    return drop(drives, params.id);
  },
  openDrive({ world, params }) {
    const drive = find(stateOf(world).drives, params.id);
    if (drive.signed_out) throw new MockError(409, 'signed_out', 'The access has ended. Connect the drive again.');
    Object.assign(drive, { open: true, used_at: world.now() });
  },
  listDriveFiles(call): S['DriveFiles'] {
    // The contract test asks without a path.
    const path = call.query.get('path');
    if (!path) return folderAt('.');
    openOne(call);
    return folderAt(path);
  },
  copyFromDrive(call) {
    const { world, body } = call;
    openOne(call);
    if (!body.site_id === !body.workspace_id) throw new MockError(422, 'invalid', 'Choose a site or a workspace.');
    const { files } = body.site_id ? partsOf({ ...call, params: { site_id: String(body.site_id) } }) : treeOf({ ...call, params: { id: String(body.workspace_id) } });
    let copied = 0;
    const held = { chosen: 0, code: 0, existing: 0 };
    // Both answers count only for what was chosen itself.
    const add = (from: string, one: Entry, to: string, chosen = false) => {
      const path = to === '.' ? one.name : `${to}/${one.name}`;
      if (one.dir) {
        if (!files.has(path)) files.set(path, { dir: true, link: false, text: '', size: 0, mode: '0755', modified: world.now() });
        for (const inner of FOLDERS[from]?.entries ?? []) add(`${from}/${inner.name}`, inner, path);
        return;
      }
      if ((one.runs || (body.workspace_id && one.steers_agents)) && !(chosen && body.code)) return void held[chosen ? 'chosen' : 'code']++;
      if (files.has(path) && !(chosen && body.overwrite)) return void held[chosen ? 'chosen' : 'existing']++;
      copied++;
      files.set(path, { dir: false, link: false, text: 'from the drive\n', size: Math.max(one.size, 0), mode: '0644', modified: world.now() });
    };
    const finish = (job: S['Job']) => {
      wanted.forEach(({ path, one }) => add(path, one, body.folder, true));
      const inside = held.code + held.existing;
      job.result = `${copied} copied, ${held.chosen + inside} skipped, 0 failed${inside ? `. Left out inside folders: ${held.code} that could run or give instructions, ${held.existing} that exist already. To copy one, choose the file itself` : ''}`;
    };
    const wanted = (body.paths as string[]).map((path) => {
      const at = path.lastIndexOf('/');
      const one = folderAt(at < 0 ? '.' : path.slice(0, at)).entries.find(({ name }) => name === path.slice(at + 1));
      if (!one) throw new MockError(404, 'not_found', 'This file does not exist.');
      return { path, one };
    });
    return startJob(world, 'drive.copy', wanted.length === 1 ? 'Copy one entry from Google Drive into example.com' : `Copy ${wanted.length} entries from Google Drive into example.com`, { ...(body.site_id && { siteId: body.site_id }), onDone: finish });
  },
} satisfies Record<string, Handler>;
