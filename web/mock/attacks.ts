import type { components } from '../src/lib/api/schema.d.ts';
import { MockError, type Handler } from './handlers.ts';

type S = components['schemas'];
/** loading: the list of countries isn't there at the first call. partial: nothing is known about the server and searches for holes, and the logs are too long. */
export type AttackState = 'found' | 'loading' | 'empty' | 'partial';

/** Attempts in 24 hours: SSH, panel, searches for holes. */
const COUNTRIES: [code: string, ssh: number, panel: number, web: number][] = [
  ['CN', 1702, 0, 138], ['US', 380, 61, 871], ['RU', 822, 0, 83], ['NL', 194, 448, 102], ['BR', 398, 0, 0], ['IN', 371, 0, 0], ['VN', 112, 0, 178], ['ID', 164, 0, 21], ['', 97, 0, 12], ['NG', 0, 96, 0], ['AR', 71, 0, 0], ['ZA', 22, 0, 9],
];
const SOURCES: [address: string, code: string, kind: S['AttackSource']['kind'], count: number][] = [
  ['203.0.113.24', 'RU', 'ssh', 612], ['198.51.100.7', 'NL', 'panel', 448], ['192.0.2.180', 'US', 'web', 301], ['2001:db8:7a1c:42::9f3', 'CN', 'ssh', 287], ['203.0.113.91', 'NG', 'panel', 44], ['192.0.2.33', '', 'ssh', 31],
];

export const attackHandlers = {
  getAttacks({ world, query }): S['Attacks'] {
    const { attacks } = world;
    if (attacks.state === 'loading') {
      attacks.state = 'found';
      throw new MockError(409, 'not_loaded', 'The list of countries is still being loaded. This takes about a minute.');
    }
    const partial = attacks.state === 'partial';
    const share = (Number(query.get('hours') ?? 24) / 24) ** 0.9;
    const scaled = (count: number) => (count ? Math.max(1, Math.round(count * share)) : 0);
    const empty = attacks.state === 'empty';
    return {
      countries: empty ? [] : COUNTRIES.map(([code, ssh, panel, web]) => ({ code, ssh: scaled(ssh), panel: scaled(panel), web: partial ? 0 : scaled(web) })).sort((a, b) => b.ssh + b.panel + b.web - a.ssh - a.panel - a.web),
      sources: empty ? [] : SOURCES.filter(([, , kind]) => !partial || kind !== 'web').map(([address, code, kind, count]) => ({ address, code, kind, count: scaled(count) })),
      home: partial ? '' : 'DE', ...(attacks.place && { place: attacks.place }), web: !partial, truncated: partial,
    };
  },
  setAttackPlace({ world, body }) {
    world.attacks.place = body;
  },
} satisfies Record<string, Handler>;
