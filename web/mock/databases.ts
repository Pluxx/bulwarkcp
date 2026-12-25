import { customerOf, find, MockError, startJob, type Handler } from './handlers.ts';
import type { components } from '../src/lib/api/schema.d.ts';
import type { World } from './world.ts';

type S = components['schemas'];

const MIB = 1024 ** 2;
const TITLES = { mariadb: 'MariaDB', postgresql: 'PostgreSQL', ldb: 'LDB' } as Record<string, string>;
/** Installed per world: PostgreSQL is there, LDB has to be installed first. */
const installed = new WeakMap<World, Set<string>>();
const componentsOf = (world: World) => installed.get(world) ?? installed.set(world, new Set(['mariadb', 'postgresql', 'docker', 'php8.4', 'nginx', 'ssh', 'git', 'wp-cli'])).get(world)!;
const SOURCES = [['mariadb', 'MariaDB', 'Ubuntu'], ['postgresql', 'PostgreSQL', 'Ubuntu'], ['ldb', 'LDB', 'Part of BulwarkCP'], ['docker', 'Docker', 'Docker'], ['php8.4', 'PHP 8.4', 'ondrej/php'], ['frankenphp8.5', 'FrankenPHP (PHP 8.5)', 'pkg.henderkes.com'], ['redis', 'Redis', 'Ubuntu'], ['nginx', 'nginx', 'nginx.org'], ['ssh', 'OpenSSH', 'Ubuntu'], ['git', 'Git', 'Ubuntu'], ['composer', 'Composer', 'getcomposer.org'], ['wp-cli', 'WP-CLI', 'wp-cli.org']] as const;
export const mockComponents = (world: World) => SOURCES.map(([id, name, source]) => ({ id, name, source, cost: 'About 200 MB of disk space.', installed: componentsOf(world).has(id) }));

export const frankenVersion = (world: World) => (componentsOf(world).has('frankenphp8.5') ? '8.5' : undefined);

const memory = new WeakMap<World, Map<string, S['DatabaseMemoryServer']['profile']>>();
const memoryOf = (world: World) => memory.get(world) ?? memory.set(world, new Map()).get(world)!;

export const databaseHandlers = {
  getDatabaseMemory: ({ world }): S['DatabaseMemory'] => ({
    server_mb: 64_205,
    servers: (['mariadb', 'postgresql'] as const).filter((engine) => componentsOf(world).has(engine)).map((engine) => ({
      engine, profile: memoryOf(world).get(engine) ?? 'small', options: [{ profile: 'small', mb: 128 }, { profile: 'medium', mb: 4096 }, { profile: 'large', mb: 16_000 }],
    })),
  }),
  setDatabaseMemory: ({ world, body }) => startJob(world, 'database.memory', 'Change the memory of the database server', { onDone: () => memoryOf(world).set(body.engine, body.profile) }),
  installComponent({ world, body }) {
    return startJob(world, 'component.install', `Install ${TITLES[body.component] ?? body.component}`, { onDone: () => (componentsOf(world).add(body.component), world.emit('system', {})) });
  },
  listPhpExtensions: ({ world }) => world.extensions,
  changePhpExtension: ({ world, body, params }) =>
    startJob(world, 'php.extension', body.installed ? `Install the extension ${body.name} for PHP ${params.version}` : `Remove the extension ${body.name} from PHP ${params.version}`, {
      onDone: () => ((world.extensions = world.extensions.map((one) => (one.name === body.name ? { ...one, installed: body.installed } : one))), world.emit('system', {})),
    }),
  createDatabase({ world, body }) {
    const { customer } = customerOf(world);
    if (customer && customer.databases >= customer.limits.databases) throw new MockError(403, 'customer_limit', `The limit of ${customer.limits.databases} databases is reached. Ask your administrator for more.`);
    if (!body.site_id) throw new MockError(422, 'invalid', 'Choose the site that uses the database.', 'site_id');
    if (!componentsOf(world).has(body.engine)) throw new MockError(409, 'engine_missing', `${TITLES[body.engine]} isn't installed. An admin can install it under Server, Components.`);
    if (world.databases.some((d) => d.engine === body.engine && d.name === body.name)) throw new MockError(422, 'invalid', 'A database with this name exists already.', 'name');
    return startJob(world, 'database.create', `Create database ${body.name}`, { siteId: body.site_id, onDone: () => (world.databases.push({ id: world.id(), engine: body.engine, name: body.name, username: body.name, size: 0, state: 'active', created_at: world.now(), site_id: body.site_id }), world.emit('database', {})) });
  },
  listDumps: ({ world, params }) => ({
    dumps: params.site_id === '1' ? [['shop-20261223-030000.sql.gz', 41, 20_000], ['shop-20261216-030000.sql.gz', 39, 620_000]].map(([name, size, ago]) => ({ path: `backups/${name}`, size: Number(size) * MIB, modified_at: world.now() - Number(ago) })) : [],
    truncated: false,
  }),
  downloadDump: () => Buffer.from('mock dump\n'),
  openLdb({ world, params }) {
    find(world.databases, params.id);
    if (!componentsOf(world).has('ldb')) throw new MockError(409, 'ldb_missing', "LDB isn't set up on this server. An admin can install it under Server, Components.");
    return { url: 'http://127.0.0.1:8444/sso.php', token: 'mock-one-time-token' };
  },
} satisfies Record<string, Handler>;
