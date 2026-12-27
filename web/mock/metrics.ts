import type { components } from '../src/lib/api/schema.d.ts';
import { MIB } from './shared.ts';

type Metric = components['schemas']['Metric'];
type Shape = { base: number; swing: number; noise: number; floor?: number };
type Entry = Metric & { shape: Shape };

const GIB = 1024 ** 3;

function metric(id: string, group: Metric['group'], title: string, unit: Metric['unit'], shape: Shape, more: Partial<Metric> = {}): Entry {
  return { id, group, title, unit, kind: 'gauge', enabled: false, default: false, ...more, shape };
}
const on = { enabled: true, default: true };

/** A server with 16 cores, two disks, two network cards and sensors. */
export function newCatalog(): Entry[] {
  const list: Entry[] = [
    metric('cpu.used', 'cpu', 'Processor', 'percent', { base: 18, swing: 12, noise: 8 }, { ...on, max: 100, warn: 90, help: 'Share of time all cores were busy' }),
    ...[['user', 'Programs', 'Time spent on programs.'], ['system', 'Kernel', 'Time spent on the kernel.'], ['iowait', 'Waiting for disks', 'Time without work because data was still on its way.'], ['steal', 'Taken by the host', 'Time the host gave to other virtual servers.']].map(([state, title, help], i) => metric(`cpu.${state}`, 'cpu', title!, 'percent', { base: [12, 5, 1, 0.1][i]!, swing: [8, 2, 1, 0][i]!, noise: 1 }, { chart: 'cpu.state', chart_title: 'What the processor does', help, max: 100 })),
    ...Array.from({ length: 16 }, (_, i) => metric(`cpu.core${i}`, 'cpu', `Core load ${i}`, 'percent', { base: 10 + i, swing: 14, noise: 14 }, { chart: 'cpu.core', chart_title: 'Core load', help: 'Share of time this core was busy.', max: 100 })),
    metric('cpu.frequency', 'cpu', 'Clock speed', 'megahertz', { base: 3400, swing: 500, noise: 200 }),
    metric('cpu.pressure', 'cpu', 'Waiting for the processor', 'percent', { base: 2, swing: 2, noise: 1 }, { chart: 'psi.cpu', max: 100, help: 'Share of time in which something waited for a free core.' }),
    metric('memory.used', 'memory', 'Memory', 'percent', { base: 34, swing: 6, noise: 2 }, { ...on, chart: 'memory', chart_title: 'Memory and swap', help: 'Memory that programs hold.', max: 100, warn: 90 }),
    metric('swap.used', 'memory', 'Swap', 'percent', { base: 5, swing: 1, noise: 0 }, { ...on, chart: 'memory', chart_title: 'Memory and swap', help: 'Memory moved to disk.', max: 100, warn: 80 }),
    metric('mem.cache', 'memory', 'File cache', 'bytes', { base: 14 * GIB, swing: 1 * GIB, noise: 0.05 * GIB }, { chart: 'memory.parts', chart_title: 'What memory is used for', help: 'Files kept in memory so that they don’t have to be read again.', max: 32 * GIB }),
    metric('mem.dirty', 'memory', 'Waiting to be written', 'bytes', { base: 24 * MIB, swing: 20 * MIB, noise: 16 * MIB }),
    metric('mem.faults', 'memory', 'Memory read back from disk', 'per_second', { base: 0.4, swing: 0.4, noise: 0.8 }, { kind: 'rate' }),
    metric('mem.pressure.some', 'memory', 'Something waits for memory', 'percent', { base: 0.6, swing: 0.5, noise: 0.4 }, { chart: 'psi.memory', chart_title: 'Waiting for memory', max: 100 }),
    metric('mem.pressure.full', 'memory', 'Everything waits for memory', 'percent', { base: 0.2, swing: 0.2, noise: 0.1 }, { chart: 'psi.memory', chart_title: 'Waiting for memory', max: 100 }),
    metric('disk.root.used', 'disk', 'Disk space used', 'bytes', { base: 212 * GIB, swing: 2 * GIB, noise: 0 }, { ...on, max: 476 * GIB, warn: 405 * GIB }),
    metric('disk.root.inodes', 'disk', 'Number of files', 'percent', { base: 11, swing: 0.2, noise: 0 }, { max: 100, warn: 90 }),
    metric('system.load1', 'system', 'Load 1 min', 'count', { base: 2.4, swing: 1.4, noise: 0.8 }, { ...on, chart: 'load' }),
    metric('system.load5', 'system', 'Load 5 min', 'count', { base: 2.2, swing: 1, noise: 0.2 }, { ...on, chart: 'load' }),
    metric('system.load15', 'system', 'Load 15 min', 'count', { base: 2.1, swing: 0.6, noise: 0.05 }, { ...on, chart: 'load' }),
    metric('system.processes', 'system', 'Processes', 'count', { base: 412, swing: 12, noise: 6 }),
    metric('system.files', 'system', 'Open files', 'count', { base: 9200, swing: 800, noise: 300 }, { max: 100_000 }),
    metric('system.io.pressure', 'system', 'Waiting for disks', 'percent', { base: 1.5, swing: 1.4, noise: 1 }, { max: 100 }),
    metric('system.uptime', 'system', 'Uptime', 'seconds', { base: 1_900_000, swing: 0, noise: 0 }),
    metric('tcp.established', 'network', 'Open connections', 'count', { base: 180, swing: 90, noise: 30 }, { chart: 'tcp', chart_title: 'Connections by state' }),
    metric('tcp.waiting', 'network', 'Closing connections', 'count', { base: 60, swing: 40, noise: 20 }, { chart: 'tcp', chart_title: 'Connections by state' }),
    metric('temp.cpu', 'temperature', 'Processor temperature', 'celsius', { base: 52, swing: 7, noise: 2 }, { ...on, max: 100, warn: 90 }),
    metric('temp.board', 'temperature', 'Mainboard', 'celsius', { base: 38, swing: 2, noise: 0.5 }),
    ...[0, 1].map((i) => metric(`temp.nvme${i}`, 'temperature', `NVMe ${i}`, 'celsius', { base: 44 + i * 3, swing: 4, noise: 1 }, { chart: 'temp.nvme', warn: 75 })),
    ...[1, 2, 3].map((i) => metric(`fan.${i}`, 'power', `Fan ${i}`, 'rpm', { base: 900 + i * 180, swing: 120, noise: 30 }, { chart: 'fans' })),
    metric('power.package', 'power', 'Processor power', 'watts', { base: 48, swing: 22, noise: 6 }),
    metric('volt.core', 'power', 'Core voltage', 'volts', { base: 1.18, swing: 0.06, noise: 0.02 }),
  ];
  for (const [i, disk] of ['nvme0n1', 'nvme1n1'].entries()) {
    const first = i === 0 ? on : {};
    list.push(
      metric(`disk.${disk}.read`, 'disk', `${disk} read`, 'bytes_per_second', { base: 3 * MIB, swing: 3 * MIB, noise: 4 * MIB }, { ...first, kind: 'rate', chart: `disk.${disk}.throughput`, chart_title: `Disk activity (${disk}): read and written` }),
      metric(`disk.${disk}.write`, 'disk', `${disk} write`, 'bytes_per_second', { base: 6 * MIB, swing: 4 * MIB, noise: 6 * MIB }, { ...first, kind: 'rate', chart: `disk.${disk}.throughput`, chart_title: `Disk activity (${disk}): read and written` }),
      metric(`disk.${disk}.iops_read`, 'disk', `${disk}: operations, read`, 'per_second', { base: 120, swing: 80, noise: 90 }, { kind: 'rate', chart: `disk.${disk}.iops` }),
      metric(`disk.${disk}.iops_write`, 'disk', `${disk}: operations, written`, 'per_second', { base: 260, swing: 140, noise: 120 }, { kind: 'rate', chart: `disk.${disk}.iops` }),
      metric(`disk.${disk}.busy`, 'disk', `${disk} busy`, 'percent', { base: 8, swing: 6, noise: 8 }, { max: 100, warn: 90 }),
    );
  }
  for (const [i, card] of ['eth0', 'eth1'].entries()) {
    const first = i === 0 ? on : {};
    list.push(
      metric(`net.${card}.in`, 'network', `${card} in`, 'bytes_per_second', { base: 2 * MIB, swing: 1.5 * MIB, noise: MIB }, { ...first, kind: 'rate', chart: `net.${card}.traffic`, chart_title: `Network (${card}): received and sent` }),
      metric(`net.${card}.out`, 'network', `${card} out`, 'bytes_per_second', { base: 5 * MIB, swing: 4 * MIB, noise: 2 * MIB }, { ...first, kind: 'rate', chart: `net.${card}.traffic`, chart_title: `Network (${card}): received and sent` }),
      metric(`net.${card}.packets_in`, 'network', `${card} packets in`, 'per_second', { base: 2400, swing: 1600, noise: 600 }, { kind: 'rate', chart: `net.${card}.packets` }),
      metric(`net.${card}.packets_out`, 'network', `${card} packets out`, 'per_second', { base: 4100, swing: 2100, noise: 700 }, { kind: 'rate', chart: `net.${card}.packets` }),
      metric(`net.${card}.errors`, 'network', `${card} errors`, 'per_second', { base: 0, swing: 0, noise: 0.02 }, { kind: 'rate' }),
    );
  }
  for (const [name, memory] of [['nginx', 60], ['mariadb', 640], ['bulwarkcp', 46], ['docker', 110]] as const) {
    list.push(
      metric(`service.${name}.memory`, 'services', `${name} memory`, 'bytes', { base: memory * MIB, swing: memory * 0.1 * MIB, noise: memory * 0.02 * MIB }),
      metric(`service.${name}.cpu`, 'services', `${name} processor`, 'percent', { base: 3, swing: 3, noise: 2 }),
    );
  }
  for (const site of ['shop', 'blog', 'docs']) {
    list.push(
      metric(`site.${site}.memory`, 'sites', `${site}: memory`, 'bytes', { base: 180 * MIB, swing: 60 * MIB, noise: 12 * MIB }, { chart: `site.${site}.memory`, max: 512 * MIB }),
      metric(`site.${site}.cpu`, 'sites', `${site}: processor`, 'percent', { base: 6, swing: 5, noise: 4 }, { chart: `site.${site}.cpu` }),
      metric(`site.${site}.read`, 'sites', `${site}: read`, 'bytes_per_second', { base: 90_000, swing: 80_000, noise: 60_000 }, { kind: 'rate', chart: `site.${site}.io`, chart_title: `${site}: disk traffic` }),
      metric(`site.${site}.write`, 'sites', `${site}: write`, 'bytes_per_second', { base: 60_000, swing: 40_000, noise: 50_000 }, { kind: 'rate', chart: `site.${site}.io`, chart_title: `${site}: disk traffic` }),
    );
  }
  for (const stack of ['minecraft', 'uptimekuma']) list.push(metric(`stack.${stack}.memory`, 'stacks', `${stack}: memory`, 'bytes', { base: 1400 * MIB, swing: 200 * MIB, noise: 30 * MIB }, { chart: 'stacks.memory' }));
  return list;
}

/** What a virtual server adds. One disk is slow and a program was ended, so that the warnings show. */
export function virtualMetrics(): Entry[] {
  const mark = { ...on, virtual: true };
  const list = [
    metric('cpu.steal', 'cpu', 'Taken by the host', 'percent', { base: 14, swing: 1, noise: 1 }, { ...mark, chart: 'cpu.states', max: 100, warn: 10, help: 'Time a virtual server was ready to run, but the host gave the processor to others.' }),
    metric('pressure.memory.full', 'memory', 'Everything waits for memory', 'percent', { base: 0.2, swing: 0.2, noise: 0.1 }, { ...mark, chart: 'pressure', max: 100, warn: 20, help: 'Share of time in which nothing could run because of memory.' }),
    metric('memory.oom_kills', 'memory', 'Ended programs', 'per_second', { base: 0, swing: 0, noise: 0 }, { ...mark, warn: 0.001, help: 'Programs the kernel ended because no memory was left.' }),
    metric('swap.in', 'memory', 'swap in', 'bytes_per_second', { base: 60_000, swing: 20_000, noise: 9000 }, { ...mark, chart: 'swap.traffic', help: 'Memory read back from the disk.' }),
    metric('swap.out', 'memory', 'swap out', 'bytes_per_second', { base: 30_000, swing: 20_000, noise: 9000 }, { ...mark, chart: 'swap.traffic', help: 'Memory written to the disk.' }),
    metric('pressure.io.full', 'disk', 'Everything waits for disks', 'percent', { base: 1.7, swing: 1, noise: 0.5 }, { ...mark, chart: 'pressure', max: 100, warn: 20, help: 'Share of time in which nothing could run because of the disks.' }),
    metric('disk.sda.read_time', 'disk', 'sda time per read', 'milliseconds', { base: 1.2, swing: 0.6, noise: 0.4 }, { ...mark, chart: 'disk.sda.time', help: 'How long a read takes on average.' }),
    metric('disk.sda.write_time', 'disk', 'sda time per write', 'milliseconds', { base: 6, swing: 3, noise: 2 }, { ...mark, chart: 'disk.sda.time', help: 'How long a write takes on average.' }),
    metric('conntrack.used', 'network', 'Connection table of the firewall', 'percent', { base: 3, swing: 1, noise: 0.5 }, { ...mark, max: 100, warn: 80, help: 'Share of the table in use. New connections fail when it is full.' }),
    metric('tcp.retransmits', 'network', 'Repeated packets', 'per_second', { base: 0.7, swing: 0.4, noise: 0.3 }, { ...mark, chart: 'tcp.trouble', help: 'Packets sent again because no answer came.' }),
  ];
  return list;
}

const hash = (text: string) => [...text].reduce((h, c) => Math.imul(h ^ c.charCodeAt(0), 16_777_619), 2_166_136_261) >>> 0;
const noise = (seed: number) => {
  const x = Math.sin(seed) * 43_758.5453;
  return x - Math.floor(x);
};

/** Always the same value for the same metric and time, so pages and tests are repeatable. */
export function valueAt({ id, shape, max }: Entry, at: number): number {
  const seed = hash(id) % 1000;
  const wave = Math.sin(at / 5400 + seed) * 0.6 + Math.sin(at / 700 + seed * 2) * 0.4;
  const value = shape.base + wave * shape.swing + (noise(Math.floor(at / 2) + seed) - 0.5) * shape.noise;
  return Math.round(Math.min(Math.max(value, 0), max ?? Infinity) * 100) / 100;
}

export function history(catalog: Entry[], hours: number, now: number) {
  const step = Math.max(60, Math.ceil((hours * 3600) / 500 / 60) * 60);
  const end = Math.floor(now / step) * step;
  const at = Array.from({ length: Math.floor((hours * 3600) / step) }, (_, i) => end - (Math.floor((hours * 3600) / step) - 1 - i) * step);
  return { step, at, series: Object.fromEntries(catalog.map((m) => [m.id, at.map((time) => valueAt(m, time))])) };
}
