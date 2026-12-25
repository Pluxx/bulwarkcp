import type { Schemas } from '#lib/api/types.ts';
import { bytes } from '#lib/format.ts';
import { messages } from '#lib/i18n/index.ts';
import { feature, isCustomer, session } from '#lib/session.svelte.ts';

export type Account = Schemas['CustomerAccount'];
export type Limits = Schemas['CustomerLimits'];

const t = messages('customer.limits', {
  sites: 'You have reached your limit of one site. An admin can raise it.|You have reached your limit of {count} sites. An admin can raise it.',
  databases: 'You have reached your limit of one database. An admin can raise it.|You have reached your limit of {count} databases. An admin can raise it.',
  storage: 'Your storage is full. Delete something, or ask an admin for more.',
  usedSites: '{used} of one site|{used} of {count} sites', usedDatabases: '{used} of one database|{used} of {count} databases', usedStorage: '{used} of {total}', unlimited: '{used}, no limit',
});

const MIB = 1024 ** 2;
export const storageFull = ({ limits, disk_bytes: used }: Account) => limits.disk_mb > 0 && used >= limits.disk_mb * MIB;
export const isFull = (account: Account, what: 'sites' | 'databases') => account[what] >= account.limits[what];

/** Why a customer can't add one more now; undefined when they can, and for everybody without limits. */
export function limitReached(what?: 'sites' | 'databases'): string | undefined {
  const account = session.user?.customer;
  if (!account) return undefined;
  if (what && isFull(account, what)) return t(what, { count: account.limits[what] });
  return storageFull(account) ? t('storage') : undefined;
}

/** May the signed-in user add keys that open a shell over SSH? An owner allows it per customer. */
export const mayUseShell = () => feature('ssh') && (!isCustomer() || session.user?.customer?.limits.shell === true);

export const storageText = ({ limits, disk_bytes: used }: Account) => (limits.disk_mb ? t('usedStorage', { used: bytes(used), total: bytes(limits.disk_mb * MIB) }) : t('unlimited', { used: bytes(used) }));
export const usageTexts = (account: Account): string[] => [
  t('usedSites', { used: account.sites, count: account.limits.sites }), t('usedDatabases', { used: account.databases, count: account.limits.databases }), storageText(account),
];
