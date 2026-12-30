import { api, ApiError, ok } from './api/client.ts';
import type { Job, Schemas } from './api/types.ts';
import { onEvent } from './events/index.svelte.ts';
import { messages } from './i18n/index.ts';
import { toast, toasts, type Toast } from './toast.svelte.ts';

const t = messages('jobs.toast', { started: 'Working…', running: '{title}…', done: '{title}: done', failed: '{title}: failed', canceled: '{title}: cancelled', show: 'Show log' });

export const isOver = (state: Job['state']) => state === 'done' || state === 'failed' || state === 'canceled';

/** Waits for its date, not for its turn. */
export const isPlanned = (job: Pick<Job, 'state' | 'run_after'>) => job.state === 'queued' && job.run_after > Date.now() / 1000;

/** The drawer on the right: a list of jobs or, with `selected`, one job with its log. */
class JobsPanel {
  open = $state(false);
  selected = $state<number>();
  /** Jobs of this tab that failed since the drawer was last open. */
  failed = $state(0);

  show(id?: number): void {
    this.failed = 0;
    unseen.clear();
    remember();
    this.selected = id;
    this.open = true;
  }

  close(): void {
    this.open = false;
    this.selected = undefined;
  }
}
export const jobsPanel = new JobsPanel();

/** The window with the log of an installation, or of what `title` says. Closing it stops nothing. */
export const jobWindow = $state<{ id?: number; title?: string }>({});

type Outcome = Pick<Job, 'id' | 'title' | 'state' | 'error'>;
const STORE = 'bcp.jobs';
const QUIET_STORE = 'bcp.jobs.quiet';
/** Jobs started in this tab whose result has to be told, with the toast that stands for them meanwhile. */
const watched = new Map<number, number | undefined>();
/** The last few that ended: a quick one can be over before the answer with its id is here. */
const ended = new Map<number, Outcome>();

/** Of a larger group: only a failure is worth a message of its own. */
const quiet = new Set<number>();

/** What to say instead of "done", for jobs that can end well and still need a look. Undefined keeps the usual words. */
type Ending = (job: Job) => Partial<Omit<Toast, 'id'>> | undefined;
const endings = new Map<number, Ending>();

/** Failed, and nobody opened the drawer since: told again after a reload. */
const unseen = new Set<number>();

/** Survives a reload, so that the result is told on the next page too. */
function remember(): void {
  try {
    sessionStorage.setItem(STORE, JSON.stringify([...watched.keys(), ...unseen]));
    sessionStorage.setItem(QUIET_STORE, JSON.stringify([...quiet]));
  } catch {
    // blocked storage: only a reload loses the result
  }
}
function remembered(store: string): number[] {
  try {
    return JSON.parse(sessionStorage.getItem(store) ?? '[]') as number[];
  } catch {
    return [];
  }
}

const showLog = (id: number) => ({ label: t('show'), run: () => jobsPanel.show(id) });

/**
 * For calls that answer with a job. A toast tells how it goes; with `log` the drawer opens at its log, for work that takes
 * long or whose log matters; with 'window' a dialog
 * does, for installations and, with a `title` of its own, for other work people wait for; with 'here' the caller shows the log itself. Returns the job's id.
 * `ending` reads the finished job and can change its message. `await startJob(ok(api.POST('/sites/{site_id}/restart', …)))`
 */
export async function startJob(call: Promise<Schemas['JobRef']>, { log = false, title, ending }: { log?: boolean | 'window' | 'here'; title?: string; ending?: Ending } = {}): Promise<number> {
  const { job_id: id } = await call;
  if (ending) endings.set(id, ending);
  watched.set(id, log ? undefined : toast(t('started'), { type: 'progress', action: showLog(id) }));
  remember();
  if (log === true) jobsPanel.show(id);
  if (log === 'window') Object.assign(jobWindow, { id, title });
  const outcome = ended.get(id);
  if (outcome) tell(outcome);
  return id;
}

/** For calls that start many jobs. The caller says once that they run; only those that fail are told one by one. */
export function watchJobs(jobs: readonly Schemas['JobRef'][]): void {
  for (const { job_id: id } of jobs) {
    watched.set(id, undefined);
    quiet.add(id);
    const outcome = ended.get(id);
    if (outcome) tell(outcome);
  }
  remember();
}

const waiting = new Map<number, () => void>();
function settle(id: number): void {
  waiting.get(id)?.();
  waiting.delete(id);
}
/** Resolves when a job that was just started here is over, or when nobody can tell any more. */
export const jobOver = (id: number) => new Promise<void>((done) => (ended.has(id) ? done() : void waiting.set(id, done)));

function tell(job: Outcome): void {
  const { id, title, state, error } = job;
  if (isOver(state)) {
    ended.set(id, job);
    if (ended.size > 20) ended.delete(ended.keys().next().value!);
    settle(id);
  }
  if (!watched.has(id)) return;
  const progress = watched.get(id);
  if (!isOver(state)) {
    if (progress) toasts.rename(progress, t('running', { title }));
    return;
  }
  watched.delete(id);
  const silent = quiet.delete(id);
  const seen = jobsPanel.open && jobsPanel.selected === id;
  if (state === 'failed' && !seen) unseen.add(id);
  remember();
  if (progress) toasts.close(progress);
  const ending = endings.get(id);
  endings.delete(id);
  if (state === 'failed') {
    if (!seen) jobsPanel.failed++;
    toast(t('failed', { title }), { type: 'error', detail: error, action: showLog(id) });
  } else if (!seen && !silent) {
    void sayEnd(job, state === 'done' ? ending : undefined);
  }
}
async function sayEnd({ id, title, state }: Outcome, ending?: Ending): Promise<void> {
  // The event says only that it ended. Without the job the usual words do.
  const own = ending && (await ok(api.GET('/jobs/{id}', { params: { path: { id } } })).then(({ job }) => ending(job), () => undefined));
  const { message = t(state === 'done' ? 'done' : 'canceled', { title }), ...more } = own ?? {};
  toast(message, { type: state === 'done' ? 'success' : 'info', action: showLog(id), fades: true, ...more });
}

/** Nobody will tell how it ended: it was deleted, or this person may not see it any more. */
function forget(id: number): void {
  const progress = watched.get(id);
  if (progress) toasts.close(progress);
  watched.delete(id);
  quiet.delete(id);
  endings.delete(id);
  unseen.delete(id);
  settle(id);
  remember();
}

/** Asks for the jobs whose events may have been missed. */
function catchUp(): void {
  for (const id of watched.keys()) {
    ok(api.GET('/jobs/{id}', { params: { path: { id } } })).then(({ job }) => tell(job), (error: unknown) => {
      if (error instanceof ApiError && (error.status === 403 || error.status === 404)) forget(id);
    });
  }
}

/** Tells the result of jobs started here. Runs with the app shell. */
export function announceJobs(): () => void {
  for (const id of remembered(QUIET_STORE)) quiet.add(id);
  for (const id of remembered(STORE)) if (!watched.has(id)) watched.set(id, undefined);
  catchUp();
  const stop = [onEvent('job', ({ data }) => tell(data)), onEvent('resync', catchUp)];
  return () => stop.forEach((end) => end());
}
