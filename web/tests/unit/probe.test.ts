import { describe, expect, it } from 'vitest';
import { columnsOf, findings, VALUES, type Result } from '../../src/lib/features/system/probe.ts';

const at = (day: number, hour: number) => new Date(2026, 11, day, hour).getTime() / 1000;
const result = (time: number, write: number, download = 10): Result => ({
  at: time, busy: 1, steal: 0, disk: { read_ms: 1, write_ms: write, slow_read_ms: 2, slow_write_ms: 9, read_speed: 5, write_speed: 5 }, network: { latency_ms: 0, lost: 100, download },
});
const days = (write: (hour: number, day: number) => number) => [1, 2, 3].flatMap((day) => Array.from({ length: 24 }, (_, hour) => result(at(day, hour), write(hour, day))));

describe('repeated measurements', () => {
  it('finds the hour that is slow every day', () => {
    expect(findings(days((hour) => (hour === 20 ? 9 : 2)), VALUES.write)).toEqual({ usual: 2, worst: 9, worstAt: at(1, 20), slowHour: 20 });
  });
  it('takes a single bad moment for no pattern', () => {
    expect(findings(days((hour, day) => (hour === 20 && day === 2 ? 90 : 2)), VALUES.write)).toEqual({ usual: 2, worst: 90, worstAt: at(2, 20) });
    expect(findings([result(at(1, 5), 3)], VALUES.write)).toEqual({ usual: 3, worst: 3, worstAt: at(1, 5) });
  });
  it('takes the lowest speed for the worst and leaves out what failed', () => {
    const list = [result(at(1, 1), 1, 10), result(at(1, 2), 1, 4), result(at(1, 3), 1, 0)];
    expect(findings(list, VALUES.download)).toMatchObject({ worst: 4, worstAt: at(1, 2) });
    expect(findings(list, VALUES.latency)).toBeUndefined();
    expect(columnsOf(list).series.download).toEqual([10, 4, null]);
  });
});
