import { afterEach, expect, test, vi } from 'vitest';
import { backoff, EventConnection, SseParser } from '#lib/events/connection.ts';
import { staleKeys } from '#lib/events/invalidate.ts';
import { keys } from '#lib/keys.ts';

afterEach(() => void vi.unstubAllGlobals());

test('the parser handles messages that are cut anywhere, comments and CRLF', () => {
  const text = ': hello\r\nid: 7\r\ndata: {"a":\r\ndata: 1}\r\n\r\nid: 8\ndata: two\n\n: ping\n\ndata: unfinished';
  for (let size = 1; size < 12; size++) {
    const seen: string[] = [];
    const parser = new SseParser((data) => seen.push(data));
    for (let i = 0; i < text.length; i += size) parser.push(text.slice(i, i + size));
    expect(seen, `chunks of ${size}`).toEqual(['{"a":\n1}', 'two']);
    expect(parser.lastEventId).toBe('8');
  }
});

test('waiting grows to 30 s and varies', () => {
  expect([0, 1, 2, 10].map((n) => backoff(n, 0.5))).toEqual([1000, 2000, 4000, 30_000]);
  expect(backoff(0, 0)).toBeLessThan(backoff(0, 1));
});

test('a new connection continues after the last event and a 401 ends it', async () => {
  vi.useFakeTimers();
  const fetchMock = vi.fn()
    .mockResolvedValueOnce(new Response('id: 42\ndata: {"type":"job"}\n\n'))
    .mockResolvedValue(new Response(null, { status: 401 }));
  vi.stubGlobal('fetch', fetchMock);
  const types: string[] = [];
  const states: string[] = [];
  new EventConnection('/api/events', (event) => types.push(event.type), (state) => states.push(state)).start();
  await vi.advanceTimersByTimeAsync(3000);
  vi.useRealTimers();
  expect(types).toEqual(['job']);
  expect(fetchMock.mock.calls[1]![1].headers['Last-Event-ID']).toBe('42');
  expect(states.at(-1)).toBe('signed_out');
  expect(fetchMock).toHaveBeenCalledTimes(2);
});

test('events make the right data stale', () => {
  expect(staleKeys({ type: 'site', site_id: 3, data: null } as never)).toContainEqual(keys.sites.one(3));
  expect(staleKeys({ type: 'system', data: null } as never)).toEqual(expect.arrayContaining([keys.session, keys.features]));
  expect(staleKeys({ type: 'job', data: { id: 1, kind: 'feature.set' } } as never)).toContainEqual(keys.session);
  expect(staleKeys({ type: 'job.log', data: { id: 1, lines: [] } } as never)).toEqual([]);
  expect(staleKeys({ type: 'resync', data: null })).toEqual([[]]);
});
