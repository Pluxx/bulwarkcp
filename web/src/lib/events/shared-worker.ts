/// <reference lib="webworker" />
import { EventConnection } from './connection.ts';
import type { StreamCommand, StreamMessage, StreamStatus } from './types.ts';

/** Holds the only event stream of this browser and passes messages on to every open tab. */
const ports = new Set<MessagePort>();
let status: StreamStatus = 'off';

const send = (message: StreamMessage) => ports.forEach((port) => port.postMessage(message));
const connection = new EventConnection('/api/events', (event) => send({ event }), (next) => {
  status = next;
  send({ status });
});

(self as unknown as SharedWorkerGlobalScope).onconnect = ({ ports: [port] }) => {
  if (!port) return;
  port.onmessage = ({ data }: MessageEvent<StreamCommand>) => {
    if (data === 'start') {
      ports.add(port);
      connection.start();
      port.postMessage({ status } satisfies StreamMessage);
      return;
    }
    ports.delete(port);
    if (ports.size === 0) connection.stop(); // the other tabs go on
    if (data === 'stop') port.postMessage({ status: 'off' } satisfies StreamMessage);
  };
};
