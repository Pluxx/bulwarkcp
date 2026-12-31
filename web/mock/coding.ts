import type { components } from '../src/lib/api/schema.d.ts';
import { drop, find, MockError, startJob, type Call, type Handler } from './handlers.ts';
import { perWorld } from './shared.ts';
import { siteHandlers, newTree, type FileTree } from './sites.ts';
import { openShell, typeInto } from './terminal.ts';
import type { World } from './world.ts';

type S = components['schemas'];

const inHours = (hours: number) => Math.floor(Date.now() / 1000) + hours * 3600;

const { get: stateOf } = perWorld((): Pick<S['Coding'], 'tools' | 'workspaces'> => ({
  tools: [
    { id: 'shell', name: 'Shell', vendor: '', any_model: false, license: '', disk_mb: 0, memory_mb: 5, version: '', builtin: true },
    { id: 'claude-code', name: 'Claude Code', vendor: 'Anthropic', any_model: false, license: 'proprietary', disk_mb: 312, memory_mb: 136, version: '2.1.352', builtin: false },
    { id: 'codex', name: 'Codex', vendor: 'OpenAI', any_model: false, license: 'Apache-2.0', disk_mb: 436, memory_mb: 110, version: '', builtin: false },
    { id: 'opencode', name: 'OpenCode', vendor: 'OpenCode', any_model: true, license: 'MIT', disk_mb: 275, memory_mb: 371, version: '', builtin: false },
    { id: 'antigravity', name: 'Antigravity', vendor: 'Google', any_model: false, license: 'proprietary', disk_mb: 360, memory_mb: 123, version: '', builtin: false },
    { id: 'pi', name: 'Pi', vendor: 'Earendil Works', any_model: true, license: 'MIT', disk_mb: 126, memory_mb: 114, version: '', builtin: false },
    { id: 'mistral-vibe', name: 'Mistral Vibe', vendor: 'Mistral AI', any_model: false, license: 'Apache-2.0', disk_mb: 600, memory_mb: 240, version: '', builtin: false },
  ],
  workspaces: [
    { id: 1, name: 'demo', state: 'ready', last_error: '', board: false, consoles: [
      { id: 11, title: '', tool: 'claude-code', folder: 'shop', sleep_minutes: 60, awake: true, state: 'waiting', replies: true, started_at: inHours(-2), memory_mb: 212, usage: [{ name: '', minutes: 300, percent: 23, resets_at: inHours(2) }, { name: '', minutes: 10_080, percent: 41, resets_at: inHours(50) }] },
      { id: 12, title: '', tool: 'shell', folder: '.', sleep_minutes: 0, awake: false, state: 'asleep', replies: false, started_at: 0, memory_mb: 0, usage: [] },
    ] },
    { id: 2, name: 'broken', state: 'failed', last_error: 'No space left on device', board: false, consoles: [] },
  ],
}));

/** For the board, whose tasks work in consoles. */
export const workspacesOf = (world: World) => stateOf(world).workspaces;

const trees = new WeakMap<S['CodingWorkspace'], FileTree>();
export function treeOf({ world, params }: Call): FileTree {
  const workspace = find(stateOf(world).workspaces, params.id);
  if (workspace.state !== 'ready') throw new MockError(409, 'conflict', 'The workspace is not ready.');
  const seeded = () => (workspace.id === 1 ? newTree(world, ['shop', 'shop/src'], { 'shop/README.md': '# Shop\n', 'shop/src/index.js': "console.log('shop');\n" }) : newTree(world, [], {}));
  return trees.get(workspace) ?? trees.set(workspace, seeded()).get(workspace)!;
}

/** The same operations as for a site, on the tree of a workspace: listFiles answers workspaceListFiles. */
const SHARED_FILES = ['listFiles', 'readFile', 'writeFile', 'uploadFile', 'downloadFile', 'makeFolder', 'renameFile', 'moveFiles', 'removeFiles', 'listTrash', 'restoreTrash', 'deleteTrash', 'emptyTrash', 'chmodFile', 'archiveFiles', 'extractFile', 'searchFiles'] as const;
const workspaceFileHandlers: Record<string, Handler> = Object.fromEntries(SHARED_FILES.map((name) => [
  `workspace${name[0]!.toUpperCase()}${name.slice(1)}`, (call: Call) => (siteHandlers[name] as Handler)({ ...call, tree: treeOf(call) }),
]));

const keys = new WeakMap<S['CodingWorkspace'], S['ProjectKey'][]>();
function keysOf({ world, params }: Call): S['ProjectKey'][] {
  const workspace = find(stateOf(world).workspaces, params.id);
  return keys.get(workspace) ?? keys.set(workspace, []).get(workspace)!;
}

const setups = new WeakMap<S['CodingWorkspace'], { variables: string[]; instructions: S['Instructions'] }>();
function setupOf({ world, params }: Call) {
  const workspace = find(stateOf(world).workspaces, params.id);
  return setups.get(workspace) ?? setups.set(workspace, { variables: ['SHOP_API_KEY'], instructions: { text: 'Write tests for every change.', own: ['Codex'] } }).get(workspace)!;
}
const DEFAULT_FOCUS = 'Mistakes that break something, security holes, missing tests. No remarks on style.';
const ANY_PROVIDER: S['ReviewProvider'][] = ['anthropic', 'openai', 'google', 'mistral', 'deepseek', 'openrouter', 'opencode', 'opencode-go'];
const REVIEWERS: Omit<S['ReviewerChoice'], 'name' | 'installed' | 'untested'>[] = [
  { tool: 'claude-code', vendor: 'Anthropic', providers: [], models: ['sonnet', 'haiku', 'opus'], budget: true },
  { tool: 'codex', vendor: 'OpenAI', providers: [], models: ['gpt-5.5', 'gpt-5.5-mini'], budget: false },
  { tool: 'opencode', vendor: '', providers: ANY_PROVIDER, models: [], budget: false },
  { tool: 'antigravity', vendor: 'Google', providers: [], models: ['gemini-3.5-pro', 'gemini-3.5-flash'], budget: false },
  { tool: 'mistral-vibe', vendor: 'Mistral', providers: [], models: ['devstral-latest'], budget: true },
  { tool: 'pi', vendor: '', providers: ANY_PROVIDER, models: [], budget: false },
];
const newReviewer = () => ({
  set: { enabled: false, tool: 'claude-code', provider: '', model: 'sonnet', focus: DEFAULT_FOCUS, minutes: 10, budget_usd: 2, daily: 20 } as Omit<S['Reviewer'], 'default_focus' | 'used_today' | 'busy' | 'tools'>,
  key: '', used: 0, job: 0, folder: '', answers: new Map<string, Omit<S['Review'], 'job_id'>>(),
});
const reviewers = new WeakMap<S['CodingWorkspace'], ReturnType<typeof newReviewer>>();
function reviewerOf({ world, params }: Pick<Call, 'world' | 'params'>) {
  const workspace = find(stateOf(world).workspaces, params.id);
  return reviewers.get(workspace) ?? reviewers.set(workspace, newReviewer()).get(workspace)!;
}
const runs = (world: World, job: number) => world.jobs.some(({ id, state }) => id === job && (state === 'queued' || state === 'running'));
const FINDINGS: S['ReviewFinding'][] = [
  { file: 'README.md', line: 0, severity: 'small', problem: 'The readme doesn’t mention the new option.' },
  { file: 'src/index.js', line: 48, severity: 'serious', problem: 'A negative number of items is accepted, so the total can go below zero. See <a href="https://example.com">here</a>.' },
  { file: 'src/a-long-folder-name/another-long-folder-name/coupon-validation.js', line: 21, severity: 'medium', problem: 'A coupon that expired today stays valid until midnight UTC, not in the time zone of the shop.' },
];
/** The last review of a workspace, for the studio. */
export function lastReview(world: World, id: number) {
  const { job, folder, answers, set } = reviewerOf({ world, params: { id: String(id) } });
  return { folder, tool: set.tool, job: world.jobs.find((one) => one.id === job), findings: answers.get(folder)?.findings.length ?? 0 };
}
const helpers = new WeakMap<S['CodingWorkspace'], S['Helper'][]>();
const cleaned = new WeakSet<Call['world']>();
const gits = new WeakMap<S['CodingWorkspace'], { folders: string[]; /** Of a folder; else that of the status. */ branches: Record<string, string>; status: S['GitStatus']; points: S['GitPoint'][] }>();
export function gitOf({ world, params }: Pick<Call, 'world' | 'params'>) {
  const workspace = find(stateOf(world).workspaces, params.id);
  const seeded = { folders: ['shop'], branches: {}, points: [{ number: 1, at: world.now() - 3600, reason: 'start' as const }], status: { branch: 'main', upstream: 'origin/main', ahead: 0, behind: 0, empty: false, more: false, changes: [{ path: 'README.md', kind: 'changed' }, { path: 'src/old.js', kind: 'deleted' }, { path: 'src/index.js', kind: 'new' }] } satisfies S['GitStatus'] };
  return gits.get(workspace) ?? gits.set(workspace, seeded).get(workspace)!;
}

function consoleOf(world: World, id: string | undefined) {
  const list = stateOf(world).workspaces.find(({ consoles }) => consoles.some((one) => one.id === Number(id)))?.consoles ?? [];
  return { list, one: find(list, id) };
}
const wake = (one: S['CodingConsole'], awake: boolean) => Object.assign(one, { awake, state: awake ? 'idle' : 'asleep', started_at: awake ? inHours(0) : 0, memory_mb: awake ? 140 : 0 });
const setVersion = ({ world, params }: Call, version: string) => () => {
  stateOf(world).tools.find(({ id }) => id === params.tool)!.version = version;
  world.emit('coding', {});
};

export const codingHandlers = {
  ...workspaceFileHandlers,
  getCoding: ({ world }): S['Coding'] => ({ ...stateOf(world), enough_memory: true, available_mb: 5120, console_mb: 1982, max_awake: stateOf(world).workspaces.some(({ board }) => board) ? 6 : 2 }),
  installCodingTool: (call) => startJob(call.world, 'coding.tool', `Install ${call.params.tool}`, { onDone: setVersion(call, '1.2.3') }),
  removeCodingTool: (call) => startJob(call.world, 'coding.tool', `Remove ${call.params.tool}`, { onDone: setVersion(call, '') }),
  createWorkspace({ world, body }) {
    const { workspaces } = stateOf(world);
    if (workspaces.some(({ name }) => name === body.name)) throw new MockError(422, 'invalid', 'A workspace with this name exists already.', 'name');
    const row: S['CodingWorkspace'] = { id: world.id(), name: body.name, state: 'pending', last_error: '', board: false, consoles: [] };
    workspaces.push(row);
    return startJob(world, 'coding.workspace', `Create workspace ${body.name}`, { onDone: () => ((row.state = 'ready'), world.emit('coding', {})) });
  },
  deleteWorkspace({ world, params }) {
    const { workspaces } = stateOf(world);
    const row = Object.assign(find(workspaces, params.id), { state: 'deleting' });
    return startJob(world, 'coding.workspace', `Delete workspace ${row.name} and its files`, { onDone: () => (drop(workspaces, params.id), world.emit('coding', {})) });
  },
  createConsole({ world, params, body: { task: _, ...body } }) {
    const { consoles } = find(stateOf(world).workspaces, params.id);
    if (consoles.some(({ tool, folder }) => tool === body.tool && folder === body.folder)) throw new MockError(422, 'invalid', 'This tool has a console in this folder already. Two would mix up their conversations.', 'folder');
    const row = { id: world.id(), title: '', ...body, awake: false, state: 'asleep', replies: false, started_at: 0, memory_mb: 0, usage: [] };
    consoles.push(row);
    world.emit('coding', {});
    return row;
  },
  updateConsole({ world, params, body }) {
    Object.assign(consoleOf(world, params.id).one, body);
    world.emit('coding', {});
  },
  getPushKey: (): S['PushKey'] => ({ key: 'BP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8' }),
  subscribePush: () => undefined,
  unsubscribePush: () => undefined,
  listConsoleScreens: ({ world }): S['ConsoleScreen'][] => stateOf(world).workspaces.flatMap(({ consoles }) => consoles).filter(({ awake }) => awake).map(({ id }) => ({
    id, at: inHours(0), text: `\u001b[1mClaude Code\u001b[0m\n\n\u001b[32m●\u001b[39m I changed the checkout and ran the tests.\n  \u001b[38;5;244mnpm test: 42 passed\u001b[39m\n\n\u001b[7m Anything else? \u001b[27m\n${'─'.repeat(100)}\n>`,
  })),
  setConsolePlan({ world, params, body }) {
    consoleOf(world, params.id).one.plan = body as S['ConsolePlan'];
    world.emit('coding', {});
  },
  listWorkspaceVariables: (call) => setupOf(call).variables,
  setWorkspaceVariable(call) {
    const setup = setupOf(call);
    setup.variables = [...new Set([...setup.variables, call.params.name!])].toSorted();
  },
  deleteWorkspaceVariable(call) {
    const setup = setupOf(call);
    setup.variables = setup.variables.filter((name) => name !== call.params.name);
  },
  getInstructions: (call) => setupOf(call).instructions,
  setInstructions(call) {
    setupOf(call).instructions.text = (call.body as S['InstructionsInput']).text;
  },
  sendToConsole({ world, params }) {
    Object.assign(consoleOf(world, params.id).one, { state: 'working', replies: false });
    world.emit('coding', {});
  },
  listRepositories: (call) => gitOf(call).folders,
  cloneRepository: (call) => startJob(call.world, 'coding.clone', 'Clone a repository into demo', { onDone: () => gitOf(call).folders.push((call.body as S['RepositoryInput']).folder) }),
  getGitStatus(call): S['GitStatus'] {
    const { status, branches } = gitOf(call);
    return { ...status, branch: branches[call.query.get('folder') ?? ''] ?? status.branch };
  },
  getGitDiff: (call): S['GitDiff'] => ({ more: false, text: `diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1,2 +1,2 @@\n # Shop\n-old line\n+new line in ${call.query.get('path')}\n` }),
  commitChanges(call) {
    const { status } = gitOf(call);
    Object.assign(status, { changes: [], ahead: status.ahead + 1 });
  },
  discardChange(call) {
    const { status } = gitOf(call);
    status.changes = status.changes.filter(({ path }) => path !== (call.body as S['DiscardInput']).path);
  },
  createWorktree(call) {
    const { folder, branch } = call.body as S['BranchInput'];
    const into = `${folder}-${branch.replaceAll('/', '-')}`;
    const { folders, branches } = gitOf(call);
    if (folders.includes(into)) throw new MockError(422, 'invalid', 'This branch exists already.', 'branch');
    folders.push(into);
    branches[into] = branch;
    return { folder: into };
  },
  getWorkspaceDisk: ({ world }) => ({ bytes: 3 * 1024 ** 3, cache_bytes: cleaned.has(world) ? 0 : 900 * 1024 ** 2 }),
  cleanWorkspace({ world }) {
    cleaned.add(world);
  },
  getHelpers: ({ world, params }): S['Helpers'] => ({
    helpers: helpers.get(find(stateOf(world).workspaces, params.id)) ?? [],
    tools: stateOf(world).tools.filter(({ builtin, version }) => !builtin && version).map(({ id }) => id),
  }),
  setHelpers({ world, params, body }) {
    const wanted = (body as S['HelpersInput']).helpers;
    if (wanted.some(({ model }) => model.includes(' '))) throw new MockError(422, 'invalid', 'Not the name of a model.', 'model');
    if (wanted.some(({ tool, model }) => ['opencode', 'pi'].includes(tool) && !model.includes('/'))) throw new MockError(422, 'invalid', 'It needs a model with its company, such as deepseek/deepseek-flash.', 'model');
    helpers.set(find(stateOf(world).workspaces, params.id), wanted);
  },
  getReviewer(call): S['Reviewer'] {
    const { set, used, job } = reviewerOf(call);
    return { ...set, default_focus: DEFAULT_FOCUS, used_today: used, busy: runs(call.world, job), tools: REVIEWERS.map((choice) => {
      const { name, version } = stateOf(call.world).tools.find(({ id }) => id === choice.tool)!;
      return { ...choice, name, installed: version !== '', untested: false };
    }) };
  },
  setReviewer(call) {
    const reviewer = reviewerOf(call);
    const { key = '', ...set } = call.body as S['ReviewerInput'];
    const same = set.tool === reviewer.set.tool && set.provider === reviewer.set.provider;
    if (!key && !(reviewer.key && same)) throw new MockError(422, 'invalid', 'Enter the API key.', 'key');
    reviewer.key = key || reviewer.key;
    reviewer.set = { ...set, enabled: true };
  },
  removeReviewer(call) {
    reviewers.delete(find(stateOf(call.world).workspaces, call.params.id));
  },
  getReview(call): S['Review'] {
    const { job, folder, answers } = reviewerOf(call);
    const wanted = call.query.get('folder') ?? '';
    const none = { at: 0, tool: '', model: '', seconds: 0, cost_cents: 0, files: 0, left_out: 0, cut: false, findings: [] };
    return { ...none, ...answers.get(wanted), job_id: folder === wanted && runs(call.world, job) ? job : 0 };
  },
  startReview(call) {
    const { world } = call;
    const reviewer = reviewerOf(call);
    const { folder } = call.body as S['PointInput'];
    if (!reviewer.set.enabled) throw new MockError(409, 'conflict', 'Switch on the reviewer first.');
    if (runs(world, reviewer.job)) throw new MockError(409, 'conflict', 'A review is running already. There is only one at a time on this server.');
    if (reviewer.used >= reviewer.set.daily) throw new MockError(409, 'conflict', `The reviewer has reached its ${reviewer.set.daily} checks for today. You can raise the limit in the workspace settings.`);
    const { changes } = gitOf(call).status;
    const onDone = () => void reviewer.answers.set(folder, { at: world.now(), tool: reviewer.set.tool, model: reviewer.set.model, seconds: 48, cost_cents: reviewer.set.tool === 'claude-code' ? 34 : 0, files: 42, left_out: 3, cut: false, findings: changes.length ? FINDINGS : [] });
    const refused = reviewer.key === 'refused' && 'The API key was refused. Enter a new one in the workspace settings.';
    const started = startJob(world, 'coding.review', `Check ${folder} in demo`, { pace: 500, onDone, ...(refused && { fails: refused }) });
    Object.assign(reviewer, { used: reviewer.used + 1, job: started.job_id, folder });
    return started;
  },
  listGitPoints: (call) => gitOf(call).points,
  createGitPoint(call) {
    const { points } = gitOf(call);
    points.unshift({ number: points.length + 1, at: call.world.now(), reason: 'hand' });
  },
  restoreGitPoint(call) {
    const { points, status } = gitOf(call);
    points.unshift({ number: points.length + 1, at: call.world.now(), reason: 'back' });
    status.changes = [];
  },
  syncRepository(call) {
    if ((call.body as S['SyncInput']).push) gitOf(call).status.ahead = 0;
  },
  listProjectKeys: (call) => keysOf(call),
  createProjectKey(call) {
    const list = keysOf(call);
    const { name } = call.body as S['ProjectKeyInput'];
    if (list.some((key) => key.name === name)) throw new MockError(422, 'invalid', 'A key with this name exists already.', 'name');
    const key = { name, public: `ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample ${name}` };
    list.push(key);
    return key;
  },
  deleteProjectKey(call) {
    const list = keysOf(call);
    const at = list.findIndex(({ name }) => name === call.params.name);
    if (at < 0) throw new MockError(404, 'not_found', 'Not found.');
    list.splice(at, 1);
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
