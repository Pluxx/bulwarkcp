import type { components } from '../src/lib/api/schema.d.ts';
import { MockError, startJob, type Handler } from './handlers.ts';
import type { World } from './world.ts';

type State = components['schemas']['PanelUpdate'];
const states = new WeakMap<World, State>();

function stateOf(world: World): State {
  const state = states.get(world) ?? {
    installed: '0.1.0', repository: true, offered: '0.2.0', security: false, checked_at: world.now() - 7200, running: false, step: '', plan: { automatic: true, hour: 4 },
    last: { from: '0.1.0', to: '0.1.1', outcome: 'rolled_back', reason: "the web interface doesn't answer", finished_at: world.now() - 3 * 86_400 },
  } satisfies State;
  states.set(world, state);
  return state;
}

/** The panel's own update. The mock skips the restart and always succeeds. */
export const panelUpdateHandlers = {
  getPanelUpdate: ({ world }) => stateOf(world),
  setPanelUpdatePlan: ({ world, body }) => void (stateOf(world).plan = body),
  startPanelUpdate({ world, body }) {
    const state = stateOf(world);
    if (body.version !== state.offered) throw new MockError(409, 'not_offered', "This version isn't offered. Reload the page.");
    return startJob(world, 'panel.update', `Update BulwarkCP to ${body.version}`, {
      onDone: () => {
        Object.assign(state, { installed: body.version, offered: '', last: { from: state.installed, to: body.version, outcome: 'updated', reason: '', finished_at: world.now() } });
        world.emit('system', {});
      },
    });
  },
} satisfies Record<string, Handler>;
