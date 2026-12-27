import { emails } from './emails.svelte.ts';

/** Bounded, because a hostile line could keep an open pattern busy for minutes. */
const ADDRESS = /[^\s@<>"'()[\]{},;:/=]{1,64}@([^\s@<>"'()[\]{},;:/=]{1,190})\.(\p{L}{2,24})(?![\p{L}\d_-])/gu;
/** "git@github.com:…" is the same for everybody, and "php@8.4.service" belongs to systemd. */
const NO_PERSON = /^git@|\.(?:service|socket|timer|slice|mount|target|scope)$/;

const hide = (text: string, start: number) => (text.length > start + 1 ? `${text.slice(0, start)}***${text.at(-1)}` : `${text.slice(0, 1)}***`);

/** "arcatraz@example.com" becomes "ar***z@e***e.com", so that a screenshot never shows an address, until somebody asks for whole ones. */
export function maskEmails(text: string): string {
  if (emails.shown || !text.includes('@')) return text;
  return text.replace(ADDRESS, (address, domain: string, ending: string) => (NO_PERSON.test(address) ? address : `${hide(address.slice(0, address.indexOf('@')), 2)}@${hide(domain, 1)}.${ending}`));
}
