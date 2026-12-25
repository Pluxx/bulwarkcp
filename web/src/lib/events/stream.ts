import { EventConnection } from './connection.ts';
import workerUrl from './shared-worker.ts?sharedworker&url';
import type { StreamCommand, StreamMessage } from './types.ts';

/** Opens the browser-wide event stream. Returns the way to send commands to it. */
export function openStream(onMessage: (message: StreamMessage) => void): (command: StreamCommand) => void {
  return typeof SharedWorker === 'undefined' ? viaElection(onMessage) : viaWorker(onMessage);
}

/** The CSP allows workers only from this policy (internal/webui/webui.go), and this only the one address. */
function trusted(url: string): string {
  const types = (globalThis as { trustedTypes?: { createPolicy(name: string, rules: { createScriptURL(url: string): string }): { createScriptURL(url: string): unknown } } }).trustedTypes;
  return (types?.createPolicy('bcp-worker', { createScriptURL: () => workerUrl }).createScriptURL(url) ?? url) as string;
}

function viaWorker(onMessage: (message: StreamMessage) => void) {
  const worker = new SharedWorker(trusted(workerUrl), { type: 'module', name: 'bcp-events' });
  worker.port.onmessage = ({ data }: MessageEvent<StreamMessage>) => onMessage(data);
  return (command: StreamCommand) => worker.port.postMessage(command);
}

/** Without SharedWorker the tab that holds the lock connects and tells the others. */
function viaElection(onMessage: (message: StreamMessage) => void) {
  const channel = new BroadcastChannel('bcp-events');
  let release: (() => void) | undefined;
  let queued: AbortController | undefined;
  channel.onmessage = ({ data }: MessageEvent<StreamMessage>) => onMessage(data);
  const tell = (message: StreamMessage) => {
    onMessage(message);
    channel.postMessage(message);
  };
  const stop = () => {
    queued?.abort();
    queued = undefined;
    release?.();
    release = undefined;
  };
  return (command: StreamCommand) => {
    if (command !== 'start') return stop();
    if (queued) return;
    queued = new AbortController();
    navigator.locks
      .request('bcp-events', { signal: queued.signal }, () => new Promise<void>((resolve) => {
        const connection = new EventConnection('/api/events', (event) => tell({ event }), (status) => tell({ status }));
        // The previous leader may have missed something between its end and this start.
        tell({ event: { type: 'resync', data: null } });
        connection.start();
        release = () => {
          connection.stop();
          resolve();
        };
      }))
      .catch(() => undefined);
  };
}
