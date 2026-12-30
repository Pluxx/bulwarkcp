import type { components } from '../src/lib/api/schema.d.ts';
import { MockError, startJob, type Handler } from './handlers.ts';
import { DAY, perWorld } from './shared.ts';

type State = components['schemas']['PanelUpdate'];
const { get: stateOf } = perWorld((world): State => ({
  installed: '0.1.0', repository: true, offered: '0.2.0', security: false, checked_at: world.now() - 7200, problem: '', running: false, step: '', plan: { automatic: true, hour: 4 },
  last: { from: '0.1.0', to: '0.1.1', outcome: 'rolled_back', reason: "the web interface doesn't answer", finished_at: world.now() - 3 * DAY },
}));

/** The panel's own update. The mock skips the restart and always succeeds. */
export const panelUpdateHandlers = {
  getPanelUpdate: ({ world }) => stateOf(world),
  setPanelUpdatePlan: ({ world, body }) => void (stateOf(world).plan = body),
  startPanelUpdate({ world, body }) {
    const state = stateOf(world);
    if (body.version !== state.offered) throw new MockError(409, 'not_offered', "This version isn't offered. Reload the page.");
    const busy = world.jobs.filter(({ kind, state: now }) => now === 'running' && kind === 'backup.run');
    if (busy.length && !body.force) throw new MockError(409, 'busy', `This runs right now, and the update would cut it off: ${busy.map(({ title }) => title).join(', ')}. Wait for it, or update anyway.`);
    return startJob(world, 'panel.update', `Update BulwarkCP to ${body.version}`, {
      onDone: () => {
        Object.assign(state, { installed: body.version, offered: '', last: { from: state.installed, to: body.version, outcome: 'updated', reason: '', finished_at: world.now() } });
        world.emit('system', {});
      },
    });
  },
} satisfies Record<string, Handler>;
