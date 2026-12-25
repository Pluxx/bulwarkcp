import type { components } from '../src/lib/api/schema.d.ts';
import { find, MockError, startJob, type Handler } from './handlers.ts';

type S = components['schemas'];
const MIB = 1024 ** 2;
const unit = (name: string, memory: number, active = 'active') => ({ name, active, sub: active === 'active' ? 'running' : 'dead', installed: true, memory: memory * MIB });
export const mockServices = [unit('nginx', 58), unit('mariadb', 640), unit('docker', 0, 'inactive'), unit('ssh', 6), unit('php8.4-fpm', 0, 'inactive'), { ...unit('crowdsec', 0, 'inactive'), installed: false }];

/** Settings, server, security, audit log, users and notification channels. */
export const adminHandlers = {
  updateSettings({ world, body }) {
    if (body.hostname && !body.hostname.includes('.')) throw new MockError(400, 'invalid', 'Enter a full host name such as panel.example.com.', 'hostname');
    const moved = ['hostname', 'panel_ips'].some((key) => JSON.stringify(world.settings[key as 'hostname']) !== JSON.stringify(body[key]));
    Object.assign(world.settings, body);
    world.emit('system', {});
    return moved ? startJob(world, 'panel.apply', body.hostname ? `Set up ${body.hostname}` : 'Close the panel for the internet') : {};
  },
  getSecurityReport: (): S['SecurityReport'] => ({
    score: 74,
    checks: [
      { id: 'updates', title: 'Security updates are waiting', state: 'critical', detail: '2 packages: openssl, curl', why: 'Known holes are attacked within hours.', fix: 'Install security updates' },
      { id: 'https', title: 'Sites without a certificate', state: 'warning', detail: 'legacy.example.com', why: 'Passwords and cookies travel readable for everyone on the way.' },
      { id: 'crowdsec', title: 'Protection from attackers', state: 'unknown', detail: 'Neither fail2ban nor CrowdSec is installed.', why: 'It blocks addresses that try passwords or scan for holes.', fix: 'Install fail2ban' },
      { id: 'firewall', title: 'The firewall is on', state: 'ok', detail: '4 rules', why: 'Only wanted ports are reachable.' },
      { id: 'second_factor', title: 'Everyone needs a second factor', state: 'ok', detail: 'Required for all accounts', why: 'A stolen password alone is not enough.' },
    ],
  }),
  listAudit({ world, query }) {
    const start = world.now();
    const actions = [['UpdateSite', 'shop'], ['Login', ''], ['CreateApiToken', 'Deploy script'], ['RestartSite', 'blog']] as const;
    const before = Number(query.get('before') ?? Infinity);
    const q = (query.get('q') ?? '').toLowerCase();
    return Array.from({ length: 250 }, (_, i) => {
      const [action, target] = actions[i % 4]!;
      return { id: 500 - i, at: start - i * 700, actor_type: i % 5 ? 'user' : 'agent', actor: i % 5 ? 'owner@example.com' : 'Ops agent', action, target, detail: { changed: ['hsts'] }, ip: '198.51.100.24', ok: i % 9 !== 0 };
    }).filter((e) => e.id < before && `${e.actor} ${e.action} ${e.target} ${e.ip}`.toLowerCase().includes(q) && (!query.get('site_id') || e.target === find(world.sites, query.get('site_id')!).name)).slice(0, 100);
  },
  inviteUser({ world, body }) {
    if (world.users.some((user) => user.email === body.email)) throw new MockError(409, 'conflict', 'Someone with this email has an account already.', 'email');
    const expires_at = world.now() + 2 * 86_400;
    world.invites.unshift({ id: world.id(), email: body.email, role: body.role, expires_at });
    return { url: 'http://localhost:4174/setup#invite-3f9c0a77', expires_at };
  },
  listInvites: ({ world }) => world.invites,
  revokeInvite: ({ world, params }) => void world.invites.splice(world.invites.indexOf(find(world.invites, params.id)), 1),
  resetSecondFactor: ({ world, params }) => void Object.assign(find(world.users, params.id), { totp: false, passkeys: 0 }),
  testChannel({ world, params }) {
    const channel = find(world.channels, params.id);
    if (channel.kind !== 'webhook') return void (channel.last_error = '');
    channel.last_error = 'hooks.example.com answered with status 500';
    throw new MockError(502, 'send_failed', `The test could not be sent: ${channel.last_error}.`);
  },
} satisfies Record<string, Handler>;
