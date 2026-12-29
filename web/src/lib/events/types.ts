import type { Job } from '../api/types.ts';

type Of<T extends string, D> = { type: T; site_id?: number | null; data: D };

/** Messages of GET /events, as published by internal/events. */
export type BcpEvent =
  | Of<'job', Pick<Job, 'id' | 'kind' | 'title' | 'state' | 'error'> & { site_id?: number | null; stack_id?: number | null }>
  | Of<'job.log', { id: number; lines: string[] }>
  | Of<'metrics', { at: number; values: Record<string, number> }>
  | Of<'site' | 'stack' | 'database' | 'certificate' | 'alert' | 'firewall' | 'change_set' | 'coding' | 'dns-records' | 'resync', { id?: number } | null>
  | Of<'system', { id?: number; rebuild?: boolean } | null>;

export type StreamStatus = 'off' | 'connecting' | 'open' | 'waiting' | 'signed_out';

/** Page to stream. */
export type StreamCommand = 'start' | 'stop' | 'bye';
/** Stream to page. */
export type StreamMessage = { event: BcpEvent } | { status: StreamStatus };
