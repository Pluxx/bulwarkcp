import type { components } from '../src/lib/api/schema.d.ts';
import { perWorld } from './shared.ts';
import { find, MockError, startJob, type Handler } from './handlers.ts';

type S = components['schemas'];
const web = (port: number, inside: number): S['StackPort'] => ({ port, container_port: inside, protocol: 'tcp', open: false, http: true });
const game = (port: number, protocol: 'tcp' | 'udp'): S['StackPort'] => ({ port, container_port: port, protocol, open: true, http: false });
const recipe = (id: string, name: string, category: S['Recipe']['category'], description: string, memory: number, ports: S['StackPort'][], fields: S['RecipeField'][] = [], console = false, login: S['Recipe']['first_login'] = 'none', notes: string[] = []): S['Recipe'] => ({
  id, name, category, description, docs: `https://docs.example.org/${id}`, fields, ports: ports.map((port) => ({ ...port, label: port.http ? 'Website' : 'Game' })), console, min_memory_mb: memory / 2, first_login: login, notes, limits: { memory_mb: memory, cpu_percent: 200, tasks: 512 },
});
const domain: S['RecipeField'] = { name: 'domain', label: 'Domain', type: 'text', default: '', required: true };
const RECIPES = [
  recipe('minecraft-java', 'Minecraft Java', 'game', 'Minecraft server for the Java Edition, with Paper, Fabric, Forge and other server types.', 3072, [game(25565, 'tcp')], [
    { name: 'eula', label: 'I accept the Minecraft EULA', type: 'bool', default: '', required: true, help: 'https://www.minecraft.net/eula' },
    { name: 'motd', label: 'Message of the day', type: 'text', default: 'A Minecraft server on BulwarkCP', max: 100 },
    { name: 'type', label: 'Server type', type: 'select', default: 'PAPER', options: ['VANILLA', 'PAPER', 'FABRIC'], option_labels: ['Vanilla', 'Paper', 'Fabric'] },
    { name: 'max_players', label: 'Players', type: 'int', default: '20', min: 1, max: 500 },
  ], true),
  recipe('valheim', 'Valheim', 'game', 'Valheim server that updates itself and saves its world every hour.', 6144, [game(2456, 'udp')], [{ name: 'password', label: 'Password', type: 'password', default: '' }]),
  recipe('nextcloud', 'Nextcloud', 'web', 'Files, calendars and contacts on your own server.', 3072, [web(18020, 80)], [domain, { name: 'admin_password', label: 'Admin password', type: 'password', default: '' }], true, 'generated'),
  recipe('umami', 'Umami', 'web', 'Small web analytics without cookies.', 1024, [web(18060, 3000)], [], false, 'generated', ['Sign in as admin with the generated password.']),
  recipe('uptime-kuma', 'Uptime Kuma', 'tool', 'Watches websites and services and sends a message when one of them is down.', 768, [web(13001, 3001)], [], false, 'first_visitor', ['The first visitor becomes the admin. Finish the setup through an SSH tunnel to the web port before you connect a domain.', 'Works only over HTTPS.']),
  recipe('vaultwarden', 'Vaultwarden', 'tool', 'Password manager that works with the Bitwarden apps.', 512, [web(18000, 80)], [domain, { name: 'signups', label: 'Anyone may register', type: 'bool', default: 'false' }], false, 'generated', ['Works only over HTTPS.']),
];
/** Like the server: a secret only says that it is set. */
function stored(values: Record<string, string>, id: string): S['StackField'][] {
  return (RECIPES.find((item) => item.id === id)?.fields ?? []).map(({ name, type }) => (type === 'password' ? { name, set: true } : { name, value: values[name] ?? '', set: Boolean(values[name]) }));
}
function lint(compose: string): S['ComposeFinding'][] {
  return [
    ...(/privileged/.test(compose) ? [{ rule: 'privileged', message: 'privileged containers are not allowed', service: 'app', blocking: true }] : []),
    ...(/image:\s*$/m.test(compose) ? [{ rule: 'syntax', message: 'needs an image or a build folder', service: 'app', blocking: true }] : []),
    ...(!/healthcheck/.test(compose) ? [{ rule: 'no-healthcheck', message: 'has no health check, so a hung app isn’t noticed', service: 'app', blocking: false }] : []),
  ];
}

const { get: filesOf } = perWorld(() => new Map([['server.properties', 'difficulty=normal\nview-distance=10\n']]));
Object.assign(RECIPES[0]!, { savegame: { extensions: ['.zip'], help: 'A ZIP file of the folder of the world, which has the file level.dat in it.' }, configs: [{ path: 'server.properties', help: 'Settings that the form has too are set again at each start' }, { path: 'bukkit.yml', help: 'Only with Paper and similar servers' }] } satisfies Partial<S['Recipe']>);
export const dockerHandlers = {
  updateStackApp({ world, params }) {
    const stack = find(world.stacks, params.id);
    return startJob(world, 'stack.upgrade', `Update the app of stack ${stack.name}`, { stackId: stack.id, onDone: () => (delete stack.app_update, world.emit('stack', { id: stack.id })) });
  },
  setStackRestart({ world, params, body }) {
    if (body.warn && !/^[\p{L}\p{Nd}{]/u.test(body.message)) throw new MockError(422, 'invalid', 'Use letters, numbers, spaces and .,:;!?()\'+- only.', 'message');
    find(world.stacks, params.id).restart = body;
  },
  measureStackDisk({ world, params }) {
    const stack = find(world.stacks, params.id);
    const measured = () => ((stack.disk = { volumes: 3 * 1024 ** 3, images: 2 * 1024 ** 3, project: 40 * 1024 ** 2, measured_at: world.now() }), world.emit('stack', { id: stack.id }));
    return startJob(world, 'stack.sizes', `Measure the disk space of stack ${stack.name}`, { onDone: measured });
  },
  cleanStack({ world, params }) {
    const stack = find(world.stacks, params.id);
    const cleaned = () => (stack.disk && (stack.disk = { ...stack.disk, images: 1024 ** 3 }), world.emit('stack', { id: stack.id }));
    return startJob(world, 'stack.clean', `Clean up stack ${stack.name}`, { stackId: stack.id, onDone: cleaned });
  },
  setStackAutoUpdate({ world, params, body }) {
    find(world.stacks, params.id).auto_update = body;
  },
  uploadSavegame: () => undefined,
  packSavegame({ world, params }) {
    const stack = find(world.stacks, params.id);
    return startJob(world, 'stack.savepack', `Copy the savegame of stack ${stack.name}`, { stackId: stack.id });
  },
  downloadSavegame: () => Buffer.from('mock savegame\n'),
  loadSavegame({ world, params }) {
    const stack = find(world.stacks, params.id);
    return startJob(world, 'stack.savegame', `Load a savegame into stack ${stack.name}`, { stackId: stack.id, onDone: () => world.emit('stack', { id: stack.id }) });
  },
  openStackConfig({ world, body }) {
    const text = filesOf(world).get(body.path);
    if (text === undefined) throw new MockError(404, 'not_found', 'The app has not made this file yet.');
    return { text, etag: String(text.length) };
  },
  saveStackConfig({ world, body }) {
    const files = filesOf(world);
    if (body.etag !== String(files.get(body.path)?.length)) throw new MockError(409, 'conflict', 'The file was changed meanwhile.');
    files.set(body.path, body.text);
    return { etag: String(body.text.length) };
  },
  listRecipes: () => RECIPES,
  createStack({ world, body }) {
    if (world.stacks.some((s) => s.name === body.name)) throw new MockError(422, 'invalid', 'A stack with this name exists already.', 'name');
    for (const { port, protocol } of body.ports) {
      const other = world.stacks.find((s) => s.ports.some((p) => p.port === port && p.protocol === protocol));
      if (other) throw new MockError(422, 'invalid', `Port ${port}/${protocol} is already used by the stack ${other.name}. Choose another one.`, 'ports');
    }
    const stack: S['Stack'] = { id: world.id(), name: body.name, recipe: body.recipe ?? '', state: 'pending', last_error: '', limits: body.limits, ports: body.ports, created_at: world.now(), compose: body.compose ?? 'services:\n  app:\n    image: example\nvolumes:\n  data:\n', containers: [], memory: 0, console: true, env: [], volumes: ['data'], restart_needed: false, fields: stored(body.fields ?? {}, body.recipe) };
    world.stacks.push(stack);
    return { ...startJob(world, 'stack.apply', `Create stack ${stack.name}`, { stackId: stack.id, onDone: () => ((stack.state = 'active'), world.emit('stack', { id: stack.id })) }), stack_id: stack.id };
  },
  updateStack({ world, params, body }) {
    const stack = find(world.stacks, params.id);
    // Like the server: a new Compose text could print the stored values.
    const keeps = (body.env ?? []).some(({ name, value }: S['EnvInput']) => !value && stack.env?.some((one) => one.name === name));
    if (body.compose && (stack.recipe || (body.compose !== stack.compose && keeps)) && world.settings.confirm_actions !== false && world.session.reauthUntil <= world.now()) throw new MockError(403, 'reauth_required', 'Confirm your identity to continue.');
    Object.assign(stack, { limits: body.limits, ports: body.ports, env: (body.env ?? []).map(({ name }: { name: string }) => ({ name })), ...(body.compose && { compose: body.compose, recipe: '' }), ...(body.fields && { fields: stored(body.fields, stack.recipe) }) });
    return startJob(world, 'stack.apply', `Update stack ${stack.name}`, { stackId: stack.id, onDone: () => world.emit('stack', { id: stack.id }) });
  },
  controlStack({ world, params, body }) {
    const stack = find(world.stacks, params.id);
    return startJob(world, 'stack.control', `${{ start: 'Start', stop: 'Stop', restart: 'Restart', update: 'Update images of' }[body.action as 'start']} stack ${stack.name}`, { stackId: stack.id, onDone: () => ((stack.state = body.action === 'stop' ? 'stopped' : 'active'), world.emit('stack', { id: stack.id })) });
  },
  showStackSecrets: () => [{ name: 'RCON_PASSWORD', value: 'q8ZtV4mKc2XwN7rJpL5dHs9B' }],
  checkCompose: ({ body }) => ({ findings: lint(body.compose) }),
} satisfies Record<string, Handler>;
