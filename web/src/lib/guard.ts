import type { SessionInfo } from './api/types.ts';

const HOME: Record<Exclude<SessionInfo['state'], 'full'>, string> = {
  setup: '/setup',
  anonymous: '/login',
  second_factor: '/login',
  enroll: '/enroll',
};

/** Where a visitor in this state has to go instead of `path`, or undefined to stay. */
export function redirectFor(state: SessionInfo['state'], path: string, search = '', next: string | null = null): string | undefined {
  if (state === 'full') return path === '/login' || path === '/enroll' ? localPath(next) : undefined;
  // Invitations use the one-time link of /setup too.
  if (path === HOME[state] || (state === 'anonymous' && path === '/setup')) return undefined;
  const keep = path !== '/' && !Object.values(HOME).includes(path);
  return HOME[state] + (keep ? `?next=${encodeURIComponent(path + search)}` : '');
}

/** Only paths of this panel, never another site: "//evil.example" and "/\evil.example" leave the origin. Browsers drop tabs and line breaks, which would turn "/<tab>/evil.example" into the first. */
export function localPath(next: string | null): string {
  return next && /^\/(?![/\\])[^\p{Cc}]*$/u.test(next) ? next : '/';
}
