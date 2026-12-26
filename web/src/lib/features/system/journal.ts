import type { Schemas } from '#lib/api/types.ts';

/** Parts of the log that are always there. Services come from the server. */
export const SOURCES = ['all', 'signin', 'kernel', 'panel'] as const;
/** Like JournalSource in internal/agent/validate. */
const KNOWN = /^(nginx|mariadb|postgresql|docker|crowdsec|fail2ban|ssh|php[78]\.\d{1,2}-fpm)$/;
export const hasJournal = (service: string) => KNOWN.test(service);
export const servicesWithLog = (services: readonly Schemas['Unit'][]) => services.filter(({ name, installed }) => installed && hasJournal(name)).map(({ name }) => name);
