import type { components } from '../src/lib/api/schema.d.ts';

type S = components['schemas'];
const PLACES = [['Clouvider', 'London, UK (10G)', 9.4, 9.1, 12.4], ['Eranium', 'Amsterdam, NL (100G)', 9.3, 9.4, 8.1], ['Leaseweb', 'Singapore, SG (10G)', 1.2, 0, 168], ['Leaseweb', 'NYC, NY, US (10G)', 3.6, 2.9, 84.2]] as const;

export const benchmark = (at: number, { disk, network, processor }: S['BenchmarkInput']): S['Benchmark'] => ({
  at,
  disk: disk ? [['4k', 201e6, 50_250], ['64k', 1.61e9, 25_100], ['512k', 2.42e9, 4_700], ['1m', 2.51e9, 2_450]].map(([block, speed, ops]) => ({ block: String(block), read: Number(speed), write: Number(speed) * 1.02, read_ops: Number(ops), write_ops: Number(ops) + 90 })) : [],
  network: network ? ['IPv4', 'IPv6'].flatMap((protocol) => PLACES.map(([provider, place, send, receive, latency]) => ({ provider, place, protocol, send: send * 1e9, receive: receive * 1e9, latency }))) : [],
  ...(processor && { processor: { single: 2105, multi: 13_803, url: 'https://browser.geekbench.com/v6/cpu/1' } }),
});
