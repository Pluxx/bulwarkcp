import { api, ApiError, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import type { Entry } from '#lib/features/sites/files/paths.ts';
import { keys } from '#lib/keys.ts';
import { queryClient } from '#lib/query.ts';

export type Drive = Schemas['Drive'];
export type DriveEntry = Schemas['DriveEntry'];

export const serviceOf = (kind: Drive['kind']) => (kind === 'gdrive' ? 'Google Drive' : 'OneDrive');
/** Where people take the access back at Microsoft, which has no call for it. */
export const MICROSOFT_ACCESS = 'https://account.live.com/consent/Manage';

export const drivesOptions = () => ({ queryKey: keys.drives.list, queryFn: () => ok(api.GET('/drives')) });
export const isClosed = (error: unknown) => error instanceof ApiError && error.code === 'drive_closed';
export const isMissing = (error: unknown) => error instanceof ApiError && error.status === 404;

/** Each listing is a process on the server that can take seconds, so a failed one is only repeated on request. */
export const driveFilesOptions = (id: number, folder: string) => ({
  queryKey: keys.drives.files(id, folder), retry: false,
  queryFn: async ({ signal }: { signal: AbortSignal }) => {
    try {
      return await ok(api.GET('/drives/{id}/files', { params: { path: { id }, query: { path: folder } }, signal }));
    } catch (error) {
      if (isClosed(error)) setOpen(id, false);
      // Perhaps the service ended the access: the list knows.
      else if (error instanceof ApiError && !isMissing(error)) void queryClient.invalidateQueries({ queryKey: keys.drives.list });
      throw error;
    }
  },
});

/** A drive that is closed keeps nothing on this page either. */
export function setOpen(id: number, open: boolean): void {
  queryClient.setQueryData<Drive[]>(keys.drives.list, (list) => list?.map((drive) => (drive.id === id ? { ...drive, open } : drive)));
  if (open) void queryClient.resetQueries({ queryKey: keys.drives.files(id) });
  else queryClient.removeQueries({ queryKey: keys.drives.files(id), type: 'inactive' });
}

/** Names for a menu, whose entries have to differ. */
export const labelsOf = (drives: readonly Drive[]) =>
  drives.map(({ name, kind }, i) => {
    const label = `${name} (${serviceOf(kind)})`;
    const before = drives.slice(0, i).filter((one) => one.name === name && one.kind === kind).length;
    return before ? `${label} ${before + 1}` : label;
  });

/** A name for a new drive that is still free. */
export function proposedName(kind: Drive['kind'], drives: readonly Pick<Drive, 'name'>[]): string {
  const taken = new Set(drives.map(({ name }) => name));
  const service = serviceOf(kind);
  let name = service;
  for (let n = 2; taken.has(name); n++) name = `${service} ${n}`;
  return name;
}

/** What has to be asked before copying `chosen` next to `left`. The server applies the answers only to what was chosen itself: in folders it leaves such files out. */
export function questionsOf(chosen: readonly DriveEntry[], left: readonly Pick<Entry, 'name' | 'dir'>[], workspace: boolean) {
  const there = new Map(left.map((entry) => [entry.name, entry.dir]));
  /** A folder can't take the place of a file, nor the other way round. */
  const clashes = chosen.filter(({ name_here, dir }) => there.has(name_here) && there.get(name_here) !== dir);
  const able = chosen.filter((entry) => !clashes.includes(entry));
  const files = able.filter(({ dir }) => !dir);
  return {
    clashes, able,
    existing: files.filter(({ name_here }) => there.has(name_here)),
    runs: files.filter(({ runs }) => runs),
    /** An agent takes instructions from them. */
    steers: files.filter(({ runs, steers_agents }) => workspace && steers_agents && !runs),
  };
}
export type Questions = ReturnType<typeof questionsOf>;
export const mustAsk = ({ existing, runs, steers }: Questions) => existing.length + runs.length + steers.length > 0;

/** The names to send. What the person leaves out isn't sent, so that the job doesn't report it as missing. */
export function namesOf({ able, existing, runs, steers }: Questions, { overwrite, code }: { overwrite: boolean; code: boolean }): string[] {
  const out = new Set([...(overwrite ? [] : existing), ...(code ? [] : [...runs, ...steers])]);
  return able.filter((entry) => !out.has(entry)).map(({ name }) => name);
}

/**
 * How many files a copy left out, from its result "1 copied, 4 skipped, 0 failed. Left out inside folders: 3 that could run …, 1 that exist already".
 * Read by the order of the numbers, which every translation keeps (a test tells). `inFolders` can be copied by choosing them.
 */
export function leftOut(result = ''): { all: number; inFolders: number } {
  const [, all = 0, , code = 0, existing = 0] = (result.match(/\d+/g) ?? []).map(Number);
  return { all, inFolders: code + existing };
}
