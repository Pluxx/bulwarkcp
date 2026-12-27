import { MockError, startJob, type Handler } from './handlers.ts';
import type { World } from './world.ts';

const TOKEN = 'mock-confirm-token';
/** Like the agent: without a confirmation the rules of before come back, and the token is only in the answer to "apply". */
function stateOf(world: World) {
  const { firewall } = world;
  if (firewall.pending && (firewall.revert_at ?? 0) <= world.now()) {
    Object.assign(firewall, { pending: false, changed: true });
    delete firewall.revert_at;
  }
  const office = firewall.rules.find((rule) => rule.port === 22 && rule.sources.length);
  return { ...firewall, warnings: office ? ['Rule 22/tcp (SSH from the office) doesn’t limit SSH: its port stays open for every address, with at most 30 new connections a minute each, so that nobody is locked out.'] : [] };
}

export const firewallHandlers = {
  getFirewall: ({ world }) => stateOf(world),
  getBlocks: ({ world }) => world.blocks,
  setBlocks({ world, body }) {
    return startJob(world, 'firewall.block', 'Block countries and networks', { onDone: () => ((world.blocks = { ...body, ranges: body.countries.length * 100 + body.networks.length, applied_at: world.now() }), world.emit('firewall', {})) });
  },
  listBans: ({ world }) => ({ tools: ['fail2ban'], bans: world.bans, total: world.bans.length, recent: 14, probes: world.probes }),
  setBanProbes: ({ world, body }) => void (world.probes = body.enabled),
  removeBan({ world, body }) {
    world.bans = world.bans.filter((ban) => ban.address !== body.address);
  },
  applyFirewall({ world }) {
    Object.assign(world.firewall, { active: true, pending: true, changed: false, revert_at: world.now() + 60 });
    return { ...stateOf(world), confirm_token: TOKEN };
  },
  confirmFirewall({ world, body }) {
    if (!stateOf(world).pending || body.token !== TOKEN) throw new MockError(409, 'reverted', 'The minute is over: the previous firewall rules are back. Apply the change again to keep it.');
    world.firewall.pending = false;
    delete world.firewall.revert_at;
    world.emit('firewall', {});
  },
} satisfies Record<string, Handler>;
