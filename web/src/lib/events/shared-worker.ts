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
    if (data === 'bye') ports.delete(port);
    else ports.add(port);
    if (data === 'start') {
      connection.start();
      port.postMessage({ status } satisfies StreamMessage);
    }
    if (data === 'stop' || ports.size === 0) connection.stop();
  };
};
