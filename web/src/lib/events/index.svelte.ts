import type { QueryKey } from '@tanstack/svelte-query';
import type { Schemas } from '../api/types.ts';
import { translateAnswer } from '../i18n/sentences.ts';
import { keys } from '../keys.ts';
import { queryClient } from '../query.ts';
import { refreshSession, session } from '../session.svelte.ts';
import { staleKeys } from './invalidate.ts';
import { openStream } from './stream.ts';
import type { BcpEvent, StreamCommand, StreamStatus } from './types.ts';

/** Kept per open job; older lines are on the server. */
const MAX_LOG_LINES = 5000;

class Stream {
  status = $state<StreamStatus>('off');
}
export const stream = new Stream();

type Handler<T extends BcpEvent['type']> = (event: Extract<BcpEvent, { type: T }>) => void;
const handlers = new Map<string, Set<(event: BcpEvent) => void>>();

/** Listen to one type of event. Returns the function that stops it: `$effect(() => onEvent('metrics', …))` */
export function onEvent<T extends BcpEvent['type']>(type: T, handler: Handler<T>): () => void {
  const list = handlers.get(type) ?? new Set();
  handlers.set(type, list.add(handler as (event: BcpEvent) => void));
  return () => list.delete(handler as (event: BcpEvent) => void);
}

/** A burst of events refreshes each list once. */
const stale = new Map<string, QueryKey>();
let flush: ReturnType<typeof setTimeout> | undefined;
function markStale(queryKeys: QueryKey[]): void {
  for (const queryKey of queryKeys) stale.set(JSON.stringify(queryKey), queryKey);
  flush ??= setTimeout(() => {
    flush = undefined;
    const batch = [...stale.values()];
    stale.clear();
    for (const queryKey of batch) void queryClient.invalidateQueries({ queryKey });
  }, 200);
}

function receive(event: BcpEvent): void {
  if (event.type === 'job.log') {
    const { id, lines } = event.data;
    queryClient.setQueryData<Schemas['JobDetail']>(keys.jobs.one(id), (old) => old && { ...old, log: [...old.log, ...lines].slice(-MAX_LOG_LINES) });
  } else if (event.type === 'metrics') {
    queryClient.setQueryData<Schemas['Dashboard']>(keys.dashboard, (old) => old && { ...old, now: { ...old.now, ...event.data.values } });
  }
  const changed = staleKeys(event);
  // The same events change how much of their limits a customer has used.
  markStale(session.user?.customer && changed.includes(keys.dashboard) ? [...changed, keys.session] : changed);
  handlers.get(event.type)?.forEach((handler) => handler(event));
}

/** The stream that broke off may continue for somebody else, who signed in in another tab meanwhile. */
let interrupted = false;
function follow(status: StreamStatus): void {
  stream.status = status;
  if (status === 'signed_out' || (status === 'open' && interrupted)) void refreshSession();
  if (status !== 'connecting') interrupted = status === 'waiting';
}

let command: ((next: StreamCommand) => void) | undefined;

/** Runs while someone is signed in. Returns the function that ends it. */
export function startEvents(): () => void {
  command ??= openStream((message) => {
    if ('event' in message) receive(translateAnswer(message.event));
    else follow(message.status);
  });
  const send = command;
  send('start');
  const leave = () => send('bye');
  const back = (event: PageTransitionEvent) => {
    if (!event.persisted) return;
    send('start');
    markStale([[]]);
  };
  addEventListener('pagehide', leave);
  addEventListener('pageshow', back);
  return () => {
    removeEventListener('pagehide', leave);
    removeEventListener('pageshow', back);
    send('stop');
  };
}
