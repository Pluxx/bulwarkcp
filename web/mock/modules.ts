import { createHash } from 'node:crypto';
import type { components } from '../src/lib/api/schema.d.ts';
import { find, MockError, startJob, type Call, type Handler } from './handlers.ts';
import { newPlayers, playersAnswer, playersDone } from './players.ts';
import type { World } from './world.ts';

type S = components['schemas'];
export type ModuleAnswer = S['ModuleAnswer'];
/** none: no module yet; unplanned: a stack without backups; untargeted: and no target either; changed: the first change is out of date when it is confirmed; broken: the first page fails. */
export type ModuleState = 'ready' | 'none' | 'unplanned' | 'untargeted' | 'changed' | 'broken';
type Mod = { id: string; title: string; about: string; downloads: number; version: string; needs?: string[] };
/** The real script cuts names at 80 characters, versions at 40 and descriptions at 250: one of each is that long. */
const CATALOG: Mod[] = [
  { id: 'Vebnzrzj', title: 'LuckPerms', about: 'A permissions plugin for Minecraft servers', downloads: 3_104_220, version: '5.5.17' },
  { id: 'fALzjamp', title: 'Chunky', about: 'Generates the world in advance, quickly and efficiently', downloads: 4_812_077, version: '1.4.55' },
  { id: 'Qx7vLm2B', title: 'Dynamic Border Synchronisation and Chunk Border Visualisation for Large Servers…', about: 'Shows the border of the world on maps, for all players and in every dimension, and keeps it the same on several servers. It works together with programs that generate the world in advance, warns players before they reach the border, and brings back anybody…', downloads: 48_210, version: 'mc1.21.8-0.6.13-paper+build.2025.06.18-b', needs: ['fALzjamp'] },
  { id: '9eGKb6K1', title: 'Simple Voice Chat', about: 'A working voice chat in Minecraft', downloads: 29_310_442, version: 'bukkit-2.6.7' },
  { id: 'swbUV1cr', title: 'BlueMap', about: 'A map of the world in the browser', downloads: 1_204_118, version: '5.14' },
  { id: 'Lu3KuzdV', title: 'CoreProtect', about: 'Logs who changed which block', downloads: 910_004, version: '23.1' },
];
const RELEASES = ['1.21.10', '1.21.9', '1.21.8', '1.21.4', '1.20.6'];
const script = (version: string, hosts: string) => `# bulwarkcp-module: 1\n# name: minecraft-mods\n# title: Mods and plugins\n# summary: Finds mods, plugins and data packs on Modrinth that fit your Minecraft server, installs them with what they need, and keeps them up to date.\n# version: ${version}\n# author: BulwarkCP\n# recipes: minecraft-java\n# hosts: ${hosts}\n# background: yes\n\ndef page(ctx):\n    return [text("Hello")]\n`;
const sha = (text: string) => createHash('sha256').update(text).digest('hex');
const MIB = 1024 ** 2;

/** `players`: how many each list of the module for players has. Without it that module isn't there. */
export function newModules(state: ModuleState, now: number, players?: number) {
  const ago = (days: number) => new Date((now - days * 86_400) * 1000).toISOString();
  const backup = (id: string, days: number, size: number, reason: S['StackBackup']['reason'], settings = true): S['StackBackup'] => ({ id: id.repeat(4), time: ago(days), size: size * MIB, reason, settings });
  return {
    state,
    installed: state === 'none' ? [] : [{ header: header(script('1.0.0', 'api.modrinth.com, modrinth.com')), added_at: now - 20 * 86_400, previous_version: '0.9.2', stacks: 1 }, ...(players === undefined ? [] : [{ header: { ...header(script('1.0.0', '')), name: 'minecraft-players', title: 'Players and worlds' }, added_at: now, previous_version: '', stacks: 1 }])] as S['Module'][],
    players: newPlayers(players ?? 0),
    /** Version of each plugin of the Minecraft stack. */
    plugins: new Map([['Vebnzrzj', '5.5.11'], ['fALzjamp', '1.4.55'], ['Qx7vLm2B', 'mc1.21.8-0.6.13-paper+build.2025.06.18-b'], ['9eGKb6K1', 'bukkit-2.6.7']]),
    game: '1.21.8',
    watching: false,
    plans: new Map<number, S['StackBackupPlan']>(state === 'unplanned' || state === 'untargeted' ? [] : [[1, { target_id: 1, hour: 4, keep_daily: 7, keep_weekly: 4, keep_monthly: 6, stop: true, enabled: true, last_run_at: now - 60_000, last_ok_at: now - 59_000, stored_bytes: 2210 * MIB }]]),
    backups: [backup('5d0c7a1e', 0.7, 1480, 'planned'), backup('91be44f2', 1.7, 1466, 'planned'), backup('0a77c3d9', 5.2, 1390, 'module'), backup('e3f1905b', 24, 0, 'restore', false)],
  };
}

function header(text: string): S['ModuleHeader'] {
  const found = Object.fromEntries([...text.matchAll(/^# ([a-z-]+): (.+)$/gm)].map(([, key, value]) => [key, value!.trim()]));
  if (found['bulwarkcp-module'] !== '1') throw new MockError(400, 'invalid', 'The first lines lack “# bulwarkcp-module: 1”, so this is no module.', 'script');
  const list = (value = '') => value.split(',').map((item) => item.trim()).filter(Boolean);
  return { name: found.name ?? '', title: found.title ?? '', summary: found.summary ?? '', version: found.version ?? '', author: found.author ?? '', recipes: list(found.recipes), hosts: list(found.hosts), ...(found.background === 'yes' && { background: true }), sha256: sha(text) };
}

const button = (label: string, action: string, args: Record<string, string> = {}, more: Partial<S['ModuleButton']> = {}): S['ModuleButton'] => ({ label, action, args, ...more });
const name = ({ id, title }: Mod, note?: string): S['ModuleCell'] => ({ text: title, url: `https://modrinth.com/project/${id}`, ...(note && { note }) });
/** Without rows the API leaves the list out. */
const table = (caption: string, columns: string[], rows: S['ModuleRow'][], empty?: string): S['ModuleBlock'] => ({ kind: 'table', caption, columns, ...(rows.length && { rows }), ...(empty && { empty }) });
const buttons = (...list: S['ModuleButton'][]): S['ModuleBlock'] => ({ kind: 'buttons', buttons: list });
const BACK = button('Back', 'home');
const searchForm = (value = '', kind = 'mod'): S['ModuleBlock'] => ({
  kind: 'form', buttons: [button('Search', 'search', {}, { primary: true })],
  fields: [{ name: 'q', label: 'Search Modrinth', type: 'search', value }, { name: 'kind', label: 'Kind', type: 'select', value: kind, options: [{ value: 'mod', label: 'Plugins' }, { value: 'datapack', label: 'Data packs' }] }],
});

/** The pages and changes of modules/minecraft-mods.star, for a Paper server. */
function answer({ world, params, body: { action, args = {} } }: Pick<Call, 'world' | 'params' | 'body'>): S['ModuleAnswer'] {
  const { modules } = world;
  const running = find(world.stacks, params.id).state === 'active';
  const { plugins } = modules;
  const mine = CATALOG.filter(({ id }) => plugins.has(id)).sort((a, b) => a.title.localeCompare(b.title));
  const old = mine.filter(({ id, version }) => plugins.get(id) !== version);
  const usersOf = (id: string) => mine.filter(({ needs }) => needs?.includes(id)).map(({ title }) => title).join(', ');
  const change = (title: string, lines: string[], warnings: string[] = []): S['ModuleAnswer'] => {
    const shown = { title, lines, warnings, sets: [{ name: 'MODRINTH_PROJECTS', old: [...plugins.keys()].map((id) => `${id}:aB3dE5fG`).join(','), new: [...plugins.keys(), 'Zz9yX8wV'].map((id) => `${id}:aB3dE5fG`).join(',') }] };
    return { change: { ...shown, commands: [], restarts: true, id: sha(JSON.stringify([shown, args])), has_plan: !!modules.plans.get(1)?.enabled } };
  };
  /** Nothing is set, only said to the console. */
  const say = (title: string, commands: string[], background?: boolean, lines: string[] = []): S['ModuleAnswer'] => {
    if (commands.length && !running) throw new MockError(409, 'not_running', 'This needs the console of the app, which only answers while the app runs. Start it first.');
    const only = { title, lines, warnings: [], sets: [], commands, restarts: false, ...(background !== undefined && { background }) };
    return { change: { ...only, id: sha(JSON.stringify(only)), has_plan: false } };
  };
  const chosen = CATALOG.find(({ id }) => id === args.project);
  const refuse = (message: string) => new MockError(422, 'module_refused', message);
  if (params.module === 'minecraft-players') return playersAnswer(modules.players, running, action, args, { say: (title, lines, commands, background) => say(title, commands, background, lines), set: change });
  switch (action) {
    case 'search': {
      const { q = '', kind = 'mod' } = args;
      if (q === 'offline') throw new MockError(502, 'module_network', 'api.modrinth.com did not answer in time.');
      const found = kind === 'mod' ? CATALOG.filter(({ title, about }) => `${title} ${about}`.toLowerCase().includes(q.toLowerCase())) : [];
      return { blocks: [
        searchForm(q, kind),
        table(`${kind === 'mod' ? 'Plugins' : 'Data packs'} for Paper ${modules.game}`, ['Name', 'Description'], found.map((mod) => ({ cells: [name(mod, plugins.has(mod.id) ? 'Installed' : `${mod.downloads} downloads`), { text: mod.about }], buttons: plugins.has(mod.id) ? [] : [button('Add', 'add', { project: mod.id, kind })] })), 'Nothing found that fits this server'),
        buttons(BACK),
      ] };
    }
    case 'updates':
      return { blocks: old.length ? [
        table('Check for updates', ['Name', 'Version', 'New version'], old.map((mod) => ({ cells: [name(mod), { text: plugins.get(mod.id)! }, { text: mod.version }], buttons: [button('Update', 'update', { project: mod.id })] }))),
        buttons(button('Update all', 'update', {}, { primary: true }), BACK),
      ] : [{ kind: 'notice', tone: 'success', text: 'Everything is up to date.' }, buttons(BACK)] };
    case 'versions':
      return { blocks: [
        { kind: 'form', fields: [{ name: 'version', label: 'Minecraft version', type: 'select', value: RELEASES[0]!, options: RELEASES.map((value, i) => ({ value, label: value === modules.game ? `${value} (now)` : i ? value : `${value} (newest)` })) }], buttons: [button('Continue', 'version', {}, { primary: true })] },
        buttons(BACK),
      ] };
    case 'version': {
      const { version = '', missing } = args;
      if (version === modules.game) throw refuse('The server already uses this version, and everything fits.');
      const lost = mine.find(({ id }) => id === 'Qx7vLm2B');
      if (lost && !missing) return { blocks: [
        { kind: 'notice', tone: 'warning', text: `Not everything has a version for Minecraft ${version}. You can wait, go on without these, or keep them at your own risk.` },
        table(`What happens with Minecraft ${version}`, ['Name', 'Version', 'New version'], [lost, ...mine.filter((mod) => mod !== lost)].map((mod) => ({ cells: [name(mod), { text: plugins.get(mod.id)! }, mod === lost ? { text: 'No version found', tone: 'danger' } : { text: old.includes(mod) ? mod.version : 'Stays', tone: 'success' }], buttons: [] }))),
        buttons(BACK, button('Go on without them', 'version', { version, missing: 'drop' }, { danger: true }), button('Keep them anyway', 'version', { version, missing: 'keep' }, { danger: true })),
      ] };
      return change(`Set Minecraft to ${version}`, [`Minecraft: ${modules.game} → ${version}`], ['The world is converted at the first start. The only way back is the backup.', 'If Paper has no build for this version yet, the server doesn’t start and the panel goes back to the version before.']);
    }
    case 'add': {
      if (!chosen) throw refuse('This project does not exist on Modrinth any more.');
      const beta = modules.state === 'changed';
      const version = beta ? `${chosen.version}-beta` : chosen.version;
      return change(`Add ${chosen.title}`, [`New: ${chosen.title} ${version}`, `Unchanged: ${plugins.size}`], beta ? [`${chosen.title} ${version} is a test version (beta).`] : []);
    }
    case 'update': {
      const some = old.filter((mod) => !chosen || mod === chosen);
      if (!some.length) throw refuse('Everything is up to date.');
      return change(some.length === 1 ? `Update ${some[0]!.title}` : `Update ${some.length} entries`, [...some.map(({ id, title, version }) => `${title}: ${plugins.get(id)} → ${version}`), `Unchanged: ${plugins.size - some.length}`]);
    }
    case 'remove': {
      if (!chosen || !plugins.has(chosen.id)) throw refuse('This entry is not in the list any more. Go back and look again.');
      const users = usersOf(chosen.id);
      return change(`Remove ${chosen.title}`, [`Removed: ${chosen.title}`, `Unchanged: ${plugins.size - 1}`], users ? [`Without ${chosen.title}, this will probably stop working: ${users}`] : []);
    }
    case 'kick':
      return say('Remove Alex from the game', ['kick Alex  See you tomorrow', 'save-all']);
    case 'watch':
      return say(modules.watching ? 'Stop pausing by itself' : 'Pause by itself when nobody plays', [], !modules.watching);
    default:
      return { blocks: [
        table('Installed', ['Name', 'Version'], mine.map((mod) => ({ cells: [name(mod, usersOf(mod.id) && `Needed by ${usersOf(mod.id)}`), { text: plugins.get(mod.id)! }], buttons: [button('Remove', 'remove', { project: mod.id }, { danger: true })] })), 'Nothing installed yet'),
        buttons(...(mine.length ? [button('Check for updates', 'updates')] : []), button('Change Minecraft version', 'versions'), button('Remove Alex', 'kick'), button(modules.watching ? 'Don’t pause by itself' : 'Pause by itself', 'watch')),
        searchForm(),
      ] };
  }
}
const installed = (world: World, name: string | undefined) => {
  const module = world.modules.installed.find(({ header: one }) => one.name === name);
  if (!module) throw new MockError(404, 'not_found', 'Not found.');
  return module;
};

export const moduleHandlers = {
  getStackBackupPlan({ world, params }) {
    const plan = world.modules.plans.get(Number(params.id));
    if (!plan) throw new MockError(404, 'not_found', 'Not found.');
    return plan;
  },
  setStackBackupPlan({ world, params, body }) {
    const plan = { last_run_at: 0, last_ok_at: 0, stored_bytes: 0, ...world.modules.plans.get(Number(params.id)), ...body };
    world.modules.plans.set(Number(params.id), plan);
    return plan;
  },
  deleteStackBackupPlan: ({ world, params }) => void world.modules.plans.delete(Number(params.id)),
  listStackBackups: ({ world, params }) => (params.id === '1' ? world.modules.backups : []),
  runStackBackup({ world, params }) {
    if (!world.modules.plans.has(Number(params.id))) throw new MockError(409, 'no_backup_plan', 'Make a backup plan for this stack first.');
    return startJob(world, 'stack.backup', `Back up ${find(world.stacks, params.id).name}`, { stackId: Number(params.id), onDone: () => void world.modules.backups.unshift({ id: sha(String(world.id())).slice(0, 32), time: new Date().toISOString(), size: 1490 * MIB, reason: 'planned', settings: true }) });
  },
  restoreStackBackup({ world, params, body }) {
    const backup = world.modules.backups.find(({ id }) => id === body.snapshot);
    if (!backup) throw new MockError(400, 'invalid', 'Choose a snapshot from the list.', 'snapshot');
    if (body.settings && !backup.settings) throw new MockError(409, 'no_settings', 'The panel doesn’t know the settings of this backup. Restore only the data.');
    return startJob(world, 'stack.restore', `Restore a backup of ${find(world.stacks, params.id).name}`, { stackId: Number(params.id) });
  },
  showStackModule(call) {
    const { modules } = call.world;
    installed(call.world, call.params.module);
    if (modules.state === 'broken' && !call.body.action) {
      modules.state = 'ready';
      throw new MockError(502, 'module_script', 'The module stopped with an error in line 42.');
    }
    return answer(call);
  },
  applyStackModule({ world, params, body }) {
    const { change } = answer({ world, params, body: body.call });
    if (!change || world.modules.state === 'changed' || change.id !== body.change) {
      world.modules.state = 'ready';
      throw new MockError(409, 'changed', 'The module proposes something else by now.');
    }
    if (change.restarts && !change.has_plan && !body.without_backup) throw new MockError(409, 'no_backup_plan', 'Make a backup plan for this stack first.');
    const { action, args = {} } = body.call;
    const { modules } = world;
    return startJob(world, 'stack.module', `Change stack ${find(world.stacks, params.id).name} with ${installed(world, params.module).header.title}`, { stackId: Number(params.id), onDone: (job) => {
      if (params.module === 'minecraft-players') return void Object.assign(job, { result: playersDone(modules.players, action, args) });
      if (action === 'watch') modules.watching = !!change.background;
      else if (action === 'kick') return void (job.result = 'Kicked Alex: See you tomorrow Saved the game');
      else if (action === 'remove') modules.plugins.delete(args.project!);
      else if (action === 'version') {
        modules.game = args.version!;
        if (args.missing === 'drop') modules.plugins.delete('Qx7vLm2B');
      } else for (const { id, version } of CATALOG) if (id === args.project || (!args.project && modules.plugins.has(id))) modules.plugins.set(id, version);
      world.emit('stack', { id: Number(params.id) });
    } });
  },
  listModules: ({ world }) => world.modules.installed,
  checkModule({ world, body }) {
    const next = header(body.script);
    const old = world.modules.installed.find(({ header: { name } }) => name === next.name)?.header;
    return { header: next, ...(old && { installed_version: old.version }), new_hosts: next.hosts.filter((host) => !old?.hosts.includes(host)), new_recipes: next.recipes.filter((recipe) => !old?.recipes.includes(recipe)), ...(next.background && !old?.background && { new_background: true }) };
  },
  addModule({ world, body }) {
    const next = header(body.script);
    if (next.sha256 !== body.sha256) throw new MockError(409, 'changed', 'This isn’t the file that was checked. Choose it again and look at what it asks for.');
    return startJob(world, 'module.add', `Add the module ${next.title}`, { onDone: () => {
      const old = world.modules.installed.find(({ header: { name } }) => name === next.name);
      if (old) Object.assign(old, { previous_version: old.header.version, header: next, added_at: world.now() });
      else world.modules.installed.push({ header: next, added_at: world.now(), previous_version: '', stacks: 0 });
    } });
  },
  removeModule({ world, params }) {
    const module = installed(world, params.module);
    return startJob(world, 'module.remove', `Remove the module ${module.header.title}`, { onDone: () => void world.modules.installed.splice(world.modules.installed.indexOf(module), 1) });
  },
  revertModule({ world, params }) {
    const module = installed(world, params.module);
    return startJob(world, 'module.back', `Go back to ${module.previous_version} of ${module.header.title}`, { onDone: () => void Object.assign(module, { header: { ...module.header, version: module.previous_version }, previous_version: '' }) });
  },
} satisfies Record<string, Handler>;

/** Only for the page of one stack, like the server. */
export const modulesOf = ({ modules }: World, recipe: string) => modules.installed.filter(({ header: { recipes } }) => recipes.includes(recipe)).map(({ header: { name, title } }) => ({ name, title }));
