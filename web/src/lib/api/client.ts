import createClient from 'openapi-fetch';
import { currentLocale, messages } from '../i18n/index.ts';
import { serverText, translateAnswer } from '../i18n/sentences.ts';
import type { paths } from './schema.d.ts';

const t = messages('api', {
  offline: 'The server did not answer. Check your connection and try again.',
  unknown: 'The server answered with status {status}.',
});

/** Every failed call ends up here. `field` names the input the message belongs to. */
export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly field: string | undefined;

  constructor(status: number, code: string, message: string, field?: string) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
    this.field = field;
  }
}

/** The person closed the dialog that asked to confirm their identity: nothing happened, nothing to report. */
export class CancelledError extends Error {
  override name = 'CancelledError';
}

type Hooks = {
  csrf: () => string;
  /** Ask the person to confirm their identity; false when they decline. */
  confirmIdentity: () => Promise<boolean>;
  /** The session is gone or its state changed: ask the server again. False when somebody else is signed in now. */
  sessionLost: () => Promise<boolean>;
};
let hooks: Hooks | undefined;

/** Connects the client to the session, once, at the start of the app. */
export function connectClient(next: Hooks): void {
  hooks = next;
}

async function send(request: Request): Promise<Response> {
  request.headers.set('Accept-Language', currentLocale()); // the assistant answers in it
  if (!['GET', 'HEAD'].includes(request.method)) request.headers.set('X-CSRF-Token', hooks?.csrf() ?? '');
  try {
    return await fetch(request);
  } catch (error) {
    if (error instanceof DOMException && error.name === 'AbortError') throw error;
    throw new ApiError(0, 'offline', t('offline'));
  }
}

async function errorCode(response: Response): Promise<string | undefined> {
  if (response.status !== 403) return undefined;
  const body: unknown = await response.clone().json().catch(() => null);
  return (body as { code?: string } | null)?.code;
}

/** Adds the CSRF token. Repeats a request once after a stale token or, on "reauth_required", after a confirmation. */
export async function guardedFetch(request: Request): Promise<Response> {
  const again = request.clone();
  const response = await send(request);
  if (!hooks) return response;
  if (response.status === 401) void hooks.sessionLost();
  switch (await errorCode(response)) {
    case 'feature_off': // switched off meanwhile
      void hooks.sessionLost();
      return response;
    case 'csrf': // another tab signed in again
      if (!(await hooks.sessionLost())) throw new CancelledError(); // never in the name of another person
      return send(again);
    case 'reauth_required':
      if (!(await hooks.confirmIdentity())) throw new CancelledError();
      return send(again);
    default:
      return response;
  }
}

export const api = createClient<paths>({
  baseUrl: typeof location === 'undefined' ? 'http://localhost/api' : `${location.origin}/api`,
  credentials: 'same-origin',
  fetch: guardedFetch,
});

/** Data of a call, or an ApiError. `ok(api.GET('/sites'))`. With `foreign` the texts aren't the server's own and stay as they are. */
export async function ok<T>(call: Promise<{ data?: T; error?: unknown; response: Response }>, { foreign = false } = {}): Promise<T> {
  const { data, error, response } = await call;
  if (response.ok) return foreign ? (data as T) : translateAnswer(data as T);
  const body = (error && typeof error === 'object' ? error : {}) as { code?: string; message?: string; field?: string };
  throw new ApiError(response.status, body.code ?? 'unknown', body.message ? serverText(body.message) : t('unknown', { status: response.status }), body.field || undefined);
}
