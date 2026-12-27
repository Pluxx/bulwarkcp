import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { startJob } from '#lib/jobs.svelte.ts';
import { isRestoredCopy } from '#lib/features/sites/files/paths.ts';
import { keys } from '#lib/keys.ts';

export type Database = Schemas['Database'];
export type Engine = Database['engine'];
/** As the server writes them into the variables of a site: databases listen on the server itself only. */
export const DB_HOST = '127.0.0.1';
export const DB_PORT: Record<Engine, string> = { mariadb: '3306', postgresql: '5432' };
export const ENGINES: Record<Engine, string> = { mariadb: 'MariaDB', postgresql: 'PostgreSQL' };

/** All databases, or those of one site. */
export const databasesOptions = (site?: number) => ({ queryKey: keys.databases.list(site ? { site } : {}), queryFn: () => ok(api.GET('/databases', { params: { query: site ? { site_id: site } : {} } })) });

/** False only when the server says so: while that is unknown, nothing is blocked. */
export const isInstalled = (system: Schemas['System'] | undefined, id: string) => system?.components.find((component) => component.id === id)?.installed ?? true;

export const installComponent = (component: string) => startJob(ok(api.POST('/system/components', { body: { component } })), { log: 'window' });

/** Dumps in backups that were unpacked into the site's files, for restoring a single database. */
async function restoredDumps(siteId: number): Promise<Schemas['Dump'][]> {
  const list = async (path: string) => (await ok(api.GET('/sites/{site_id}/files', { params: { path: { site_id: siteId }, query: { path } } }))).entries;
  const copies = (await list('.')).filter(({ name, dir, link }) => dir && !link && isRestoredCopy(name));
  const found = await Promise.all(copies.map(async ({ name: copy }) => {
    // A copy that is still being unpacked may have no such folder yet.
    const entries = await list(`${copy}/backups`).catch(() => []);
    return entries.filter(({ name, dir, link }) => !dir && !link && /\.sql(\.gz)?$/.test(name)).map(({ name, size, modified }) => ({ path: `app/${copy}/backups/${name}`, size, modified_at: modified }));
  }));
  return found.flat().sort((a, b) => b.modified_at - a.modified_at);
}
export const restoredDumpsOptions = (siteId: number) => ({ queryKey: keys.sites.sub(siteId, 'dumps', 'restored'), queryFn: () => restoredDumps(siteId), staleTime: 0 });
/** Dumps in the backups folder of a site, newest first. */
export const dumpsOptions = (siteId: number) => ({ queryKey: keys.sites.sub(siteId, 'dumps'), queryFn: () => ok(api.GET('/sites/{site_id}/dumps', { params: { path: { site_id: siteId } } })), staleTime: 0 });
export const dumpUrl = (siteId: number, path: string) => (path.startsWith('app/') ? `/api/sites/${siteId}/files/raw?path=${encodeURIComponent(path.slice(4))}` : `/api/sites/${siteId}/dumps/raw?path=${encodeURIComponent(path)}`);
