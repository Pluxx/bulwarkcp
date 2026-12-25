import { SvelteMap } from 'svelte/reactivity';
import type { Schemas } from '#lib/api/types.ts';
import { hasAdmin, type Kind } from './draft.ts';
import { isGenerated, type AdminSetup } from './wordpress.ts';

export type Login = { app: Kind; user: string; /** Only a generated one: nobody has seen it yet. */ password?: string };
export type Started = { job: number; login?: Login; /** Names that did not point to this server when the site was created. */ away?: Schemas['DnsCheck'][] };

/** What a person needs right after creating a site or installing an app, by site. In this tab until the next reload: the server never tells the password. */
export const started = new SvelteMap<number, Started>();

export const loginOf = (app: Kind, { admin_user: user, admin_password: password }: AdminSetup): Login | undefined =>
  hasAdmin(app) ? { app, user, ...(isGenerated(password) && { password }) } : undefined;
