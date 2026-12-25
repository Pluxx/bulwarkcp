import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { ApiError, CancelledError, connectClient, guardedFetch, ok } from '#lib/api/client.ts';

const answer = (status: number, body?: object) => new Response(body ? JSON.stringify(body) : null, { status, headers: { 'Content-Type': 'application/json' } });
const post = () => new Request('http://localhost/api/sites', { method: 'POST', body: '{"name":"shop"}' });
const hooks = { csrf: vi.fn(() => 'one'), confirmIdentity: vi.fn(async () => true), sessionLost: vi.fn(async () => true) };
const fetchMock = vi.fn<(request: Request) => Promise<Response>>();

beforeEach(() => {
  vi.stubGlobal('fetch', fetchMock);
  connectClient(hooks);
});
afterEach(() => {
  vi.resetAllMocks();
  hooks.csrf.mockReturnValue('one');
  hooks.confirmIdentity.mockResolvedValue(true);
  hooks.sessionLost.mockResolvedValue(true);
});

describe('guardedFetch', () => {
  test('sends the CSRF token only with changes', async () => {
    fetchMock.mockImplementation(async () => answer(200, {}));
    await guardedFetch(post());
    await guardedFetch(new Request('http://localhost/api/sites'));
    expect(fetchMock.mock.calls.map(([request]) => request.headers.get('X-CSRF-Token'))).toEqual(['one', null]);
  });

  test('repeats the call with its body after the identity was confirmed', async () => {
    fetchMock.mockResolvedValueOnce(answer(403, { code: 'reauth_required' })).mockResolvedValueOnce(answer(204));
    expect((await guardedFetch(post())).status).toBe(204);
    expect(await fetchMock.mock.calls[1]![0].text()).toBe('{"name":"shop"}');
  });

  test('stops without a second call when the person declines', async () => {
    hooks.confirmIdentity.mockResolvedValue(false);
    fetchMock.mockResolvedValue(answer(403, { code: 'reauth_required' }));
    await expect(guardedFetch(post())).rejects.toBeInstanceOf(CancelledError);
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  test('repeats once with the new token after a stale one', async () => {
    hooks.csrf.mockReturnValueOnce('old').mockReturnValue('new');
    fetchMock.mockImplementation(async () => answer(403, { code: 'csrf' }));
    expect((await guardedFetch(post())).status).toBe(403);
    expect(hooks.sessionLost).toHaveBeenCalledOnce();
    expect(fetchMock.mock.calls.map(([request]) => request.headers.get('X-CSRF-Token'))).toEqual(['old', 'new']);
  });

  test('never repeats a call in the name of somebody else', async () => {
    hooks.sessionLost.mockResolvedValue(false);
    fetchMock.mockResolvedValue(answer(403, { code: 'csrf' }));
    await expect(guardedFetch(post())).rejects.toBeInstanceOf(CancelledError);
    expect(fetchMock).toHaveBeenCalledOnce();
  });

  test('checks the session after a 401 but does not repeat', async () => {
    fetchMock.mockResolvedValue(answer(401, { code: 'unauthenticated' }));
    await guardedFetch(post());
    expect(hooks.sessionLost).toHaveBeenCalledOnce();
    expect(fetchMock).toHaveBeenCalledOnce();
  });
});

test('ok turns an answer into data or a typed error', async () => {
  await expect(ok(Promise.resolve({ data: 1, response: answer(200) }))).resolves.toBe(1);
  const failed = ok(Promise.resolve({ error: { code: 'invalid', message: 'Taken', field: 'name' }, response: answer(422) }));
  await expect(failed).rejects.toMatchObject({ status: 422, code: 'invalid', message: 'Taken', field: 'name' });
  await expect(ok(Promise.resolve({ error: 'bad gateway', response: answer(502) }))).rejects.toBeInstanceOf(ApiError);
});
