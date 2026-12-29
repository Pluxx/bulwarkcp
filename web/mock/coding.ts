import type { components } from '../src/lib/api/schema.d.ts';
import { drop, find, MockError, startJob, type Call, type Handler } from './handlers.ts';
import { perWorld } from './shared.ts';
import { openShell, typeInto } from './terminal.ts';
import type { World } from './world.ts';

type S = components['schemas'];

const { get: stateOf } = perWorld((): Pick<S['Coding'], 'tools' | 'workspaces'> => ({
  tools: [
    { id: 'shell', name: 'Shell', vendor: '', license: '', disk_mb: 0, memory_mb: 5, version: '', builtin: true },
    { id: 'claude-code', name: 'Claude Code', vendor: 'Anthropic', license: 'proprietary', disk_mb: 312, memory_mb: 136, version: '2.1.352', builtin: false },
    { id: 'codex', name: 'Codex', vendor: 'OpenAI', license: 'Apache-2.0', disk_mb: 436, memory_mb: 110, version: '', builtin: false },
    { id: 'opencode', name: 'OpenCode', vendor: 'OpenCode', license: 'MIT', disk_mb: 275, memory_mb: 371, version: '', builtin: false },
  ],
  workspaces: [
    { id: 1, name: 'demo', state: 'ready', last_error: '', consoles: [
      { id: 11, tool: 'claude-code', folder: 'shop', sleep_minutes: 60, awake: true, memory_mb: 212 },
      { id: 12, tool: 'shell', folder: '.', sleep_minutes: 0, awake: false, memory_mb: 0 },
    ] },
    { id: 2, name: 'broken', state: 'failed', last_error: 'No space left on device', consoles: [] },
  ],
}));

function consoleOf(world: World, id: string | undefined) {
  const list = stateOf(world).workspaces.find(({ consoles }) => consoles.some((one) => one.id === Number(id)))?.consoles ?? [];
  return { list, one: find(list, id) };
}
const wake = (one: S['CodingConsole'], awake: boolean) => Object.assign(one, { awake, memory_mb: awake ? 140 : 0 });
const setVersion = ({ world, params }: Call, version: string) => () => {
  stateOf(world).tools.find(({ id }) => id === params.tool)!.version = version;
  world.emit('coding', {});
};

export const codingHandlers = {
  getCoding: ({ world }): S['Coding'] => ({ ...stateOf(world), enough_memory: true, available_mb: 5120, console_mb: 1982, max_awake: 2 }),
  installCodingTool: (call) => startJob(call.world, 'coding.tool', `Install ${call.params.tool}`, { onDone: setVersion(call, '1.2.3') }),
  removeCodingTool: (call) => startJob(call.world, 'coding.tool', `Remove ${call.params.tool}`, { onDone: setVersion(call, '') }),
  createWorkspace({ world, body }) {
    const { workspaces } = stateOf(world);
    if (workspaces.some(({ name }) => name === body.name)) throw new MockError(422, 'invalid', 'A workspace with this name exists already.', 'name');
    const row: S['CodingWorkspace'] = { id: world.id(), name: body.name, state: 'pending', last_error: '', consoles: [] };
    workspaces.push(row);
    return startJob(world, 'coding.workspace', `Create workspace ${body.name}`, { onDone: () => ((row.state = 'ready'), world.emit('coding', {})) });
  },
  deleteWorkspace({ world, params }) {
    const { workspaces } = stateOf(world);
    const row = Object.assign(find(workspaces, params.id), { state: 'deleting' });
    return startJob(world, 'coding.workspace', `Delete workspace ${row.name} and its files`, { onDone: () => (drop(workspaces, params.id), world.emit('coding', {})) });
  },
  createConsole({ world, params, body }) {
    const { consoles } = find(stateOf(world).workspaces, params.id);
    if (consoles.some(({ tool, folder }) => tool === body.tool && folder === body.folder)) throw new MockError(422, 'invalid', 'This tool has a console in this folder already. Two would mix up their conversations.', 'folder');
    const row = { id: world.id(), ...body, awake: false, memory_mb: 0 };
    consoles.push(row);
    world.emit('coding', {});
    return row;
  },
  deleteConsole({ world, params }) {
    drop(consoleOf(world, params.id).list, params.id);
    world.emit('coding', {});
  },
  sleepConsole({ world, params }) {
    wake(consoleOf(world, params.id).one, false);
    world.emit('coding', {});
  },
  openConsole({ world, params, body }) {
    wake(consoleOf(world, params.id).one, true);
    world.emit('coding', {});
    return { id: openShell(world, 0, 'console', body) };
  },
  writeConsole: ({ params, body }) => typeInto(params.terminal!, body),
} satisfies Record<string, Handler>;
