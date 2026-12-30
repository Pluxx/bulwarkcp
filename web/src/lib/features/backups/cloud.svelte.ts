import type { CloudKind } from './backup.ts';

const GUID = /^[\da-f]{8}(-[\da-f]{4}){3}-[\da-f]{12}$/i;
const GOOGLE_ID = '.apps.googleusercontent.com';

/** What somebody typed about their app. It outlives the dialog, so that going back loses nothing. */
export class AppDetails {
  client_id = $state('');
  client_secret = $state('');
  tenant = $state('');
}

/** The usual mistakes when copying, each a key of the texts in CloudSignIn. */
export function idMistake(kind: CloudKind, id: string) {
  if (!id) return undefined;
  if (kind === 'onedrive') return GUID.test(id) ? undefined : 'idMicrosoft';
  return id.startsWith('GOCSPX-') ? 'idIsSecret' : id.endsWith(GOOGLE_ID) ? undefined : 'idGoogle';
}
export function secretMistake(kind: CloudKind, secret: string) {
  if (kind === 'onedrive') return GUID.test(secret) ? 'secretNoValue' : undefined;
  return secret.endsWith(GOOGLE_ID) ? 'secretIsId' : undefined;
}
/** Some browsers copy an address without its start. */
export const wholeAddress = (typed: string) => typed.trim().replace(/^(?=(127\.0\.0\.1|localhost)[:/])/, 'http://');
/** `signIn`: the page that this answer has to come from. */
export function addressMistake(address: string, signIn: string) {
  if (!address) return undefined;
  const url = URL.canParse(address) ? new URL(address) : undefined;
  if (url?.protocol !== 'http:' || !['127.0.0.1', 'localhost'].includes(url.hostname)) return 'addressWrong';
  const has = (name: string) => Boolean(url.searchParams.get(name));
  if (!has('state') || !(has('code') || has('error'))) return 'addressEmpty';
  return url.searchParams.get('state') === new URL(signIn).searchParams.get('state') ? undefined : 'addressOld';
}
