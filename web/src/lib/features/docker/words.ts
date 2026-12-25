import { bytes, number } from '#lib/format.ts';
import { messages } from '#lib/i18n/index.ts';
import type { Limits, Port, Stack } from './stack.ts';

const t = messages('docker.words', {
  open: 'Open to the internet', some: 'Open only for {sources}', site: 'Only on this server, for a site in front of it', unfixed: 'Closed to the internet, Docker picks the port', closed: 'Closed to the internet', cores: 'one processor core|{count} processor cores', tasks: 'one process|{count} processes',
  running: 'Running', deleting: 'Deleting',
});
export function reach({ port, http, open, sources }: Port): string {
  if (!port) return t('unfixed');
  if (http) return t('site');
  if (!open) return t('closed');
  return sources?.length ? t('some', { sources: sources.join(', ') }) : t('open');
}
/** Docker picks the port on the server when it is 0; then the port inside the container is shown. */
export const portName = ({ port, container_port: inside, protocol }: Port) => `${port || `*:${inside}`}/${protocol.toUpperCase()}`;
export const memoryText = (mb: number) => bytes(mb * 1024 ** 2);
export const coresText = (percent: number) => (percent % 100 ? `${number(percent)} %` : t('cores', { count: percent / 100 }));
export const limitsText = ({ memory_mb: memory, cpu_percent: cpu, tasks }: Limits) => [memoryText(memory), coresText(cpu), t('tasks', { count: tasks })].join(', ');
/** Word for a state that the badge would name differently. */
export const stackState = (state: Stack['state']) => (state === 'active' ? t('running') : state === 'deleting' ? t('deleting') : undefined);
