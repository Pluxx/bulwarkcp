import { createContext } from 'svelte';
import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { keys } from '#lib/keys.ts';

type RawQuery = { path: string; offset: number; final: boolean; overwrite: boolean };

const octets = <T extends object>(params: T, piece: Blob | '', signal?: AbortSignal) => ({
  params, headers: { 'Content-Type': 'application/octet-stream' }, body: piece as unknown as string, bodySerializer: (body: string) => body, ...(signal && { signal }),
});

/** Whose files the manager shows: those of a site or of the projects of a workspace. */
export type FileSource = {
  /** Chooses the words: a workspace has projects and no site. */
  kind: 'site' | 'workspace';
  /** Below this key is everything that was read from here. */
  key: (part: 'files' | 'trash', ...rest: unknown[]) => readonly unknown[];
  /** Job events name their site, those of a workspace name none. */
  ownsJob: (site: number | null | undefined) => boolean;
  /** Names this place as the target of a copy from a cloud drive. */
  target: { site_id: number } | { workspace_id: number };
  /** Only sites have backups, whose unpacked copies can be put back. */
  canPutBack: boolean;
  /** Loading from a URL; only sites have it. */
  fetch?: (body: Schemas['FetchInput']) => Promise<Schemas['JobRef']>;
  rawUrl: (path: string) => string;
  list: (path: string, signal: AbortSignal) => Promise<Schemas['FileList']>;
  read: (path: string) => Promise<Schemas['FileContent']>;
  write: (body: Schemas['FileWrite']) => Promise<Schemas['Etag']>;
  upload: (query: RawQuery, piece: Blob | '', signal?: AbortSignal) => Promise<unknown>;
  makeFolder: (body: Schemas['PathInput']) => Promise<unknown>;
  rename: (body: Schemas['RenameInput']) => Promise<unknown>;
  move: (body: Schemas['MoveFilesInput']) => Promise<{ results: Schemas['FileResult'][] }>;
  remove: (body: Schemas['RemoveFilesInput']) => Promise<{ results: Schemas['FileResult'][] }>;
  chmod: (body: Schemas['ChmodInput']) => Promise<unknown>;
  search: (path: string, text: string, signal: AbortSignal) => Promise<Schemas['SearchResult']>;
  archive: (body: Schemas['ArchiveInput']) => Promise<Schemas['JobRef']>;
  extract: (body: Schemas['PathInput']) => Promise<Schemas['JobRef']>;
  trash: () => Promise<Schemas['TrashList']>;
  restore: (body: Schemas['TrashIds']) => Promise<{ results: Schemas['FileResult'][] }>;
  deleteTrash: (body: Schemas['TrashIds']) => Promise<unknown>;
  emptyTrash: () => Promise<Schemas['JobRef']>;
};

export const [fileSource, setFileSource] = createContext<FileSource>();

export const siteFiles = (site_id: number): FileSource => {
  const path = { site_id };
  const params = { path };
  return {
    kind: 'site',
    key: (part, ...rest) => keys.sites.sub(site_id, part, ...rest),
    ownsJob: (site) => site === site_id,
    target: { site_id },
    canPutBack: true,
    fetch: (body) => ok(api.POST('/sites/{site_id}/files/fetch', { params, body })),
    rawUrl: (file) => `/api/sites/${site_id}/files/raw?path=${encodeURIComponent(file)}`,
    list: (folder, signal) => ok(api.GET('/sites/{site_id}/files', { params: { path, query: { path: folder } }, signal })),
    read: (file) => ok(api.GET('/sites/{site_id}/files/content', { params: { path, query: { path: file } } })),
    write: (body) => ok(api.PUT('/sites/{site_id}/files/content', { params, body })),
    upload: (query, piece, signal) => ok(api.PUT('/sites/{site_id}/files/raw', octets({ path, query }, piece, signal))),
    makeFolder: (body) => ok(api.POST('/sites/{site_id}/files/mkdir', { params, body })),
    rename: (body) => ok(api.POST('/sites/{site_id}/files/rename', { params, body })),
    move: (body) => ok(api.POST('/sites/{site_id}/files/move', { params, body })),
    remove: (body) => ok(api.POST('/sites/{site_id}/files/remove', { params, body })),
    chmod: (body) => ok(api.POST('/sites/{site_id}/files/chmod', { params, body })),
    search: (folder, text, signal) => ok(api.GET('/sites/{site_id}/files/search', { params: { path, query: { path: folder, text } }, signal })),
    archive: (body) => ok(api.POST('/sites/{site_id}/files/archive', { params, body })),
    extract: (body) => ok(api.POST('/sites/{site_id}/files/extract', { params, body })),
    trash: () => ok(api.GET('/sites/{site_id}/files/trash', { params })),
    restore: (body) => ok(api.POST('/sites/{site_id}/files/trash/restore', { params, body })),
    deleteTrash: (body) => ok(api.POST('/sites/{site_id}/files/trash/delete', { params, body })),
    emptyTrash: () => ok(api.POST('/sites/{site_id}/files/trash/empty', { params })),
  };
};

export const workspaceFiles = (id: number): FileSource => {
  const path = { id };
  const params = { path };
  return {
    kind: 'workspace',
    key: (part, ...rest) => keys.workspaceFiles(id, part, ...rest),
    ownsJob: (site) => !site,
    target: { workspace_id: id },
    canPutBack: false,
    rawUrl: (file) => `/api/coding/workspaces/${id}/files/raw?path=${encodeURIComponent(file)}`,
    list: (folder, signal) => ok(api.GET('/coding/workspaces/{id}/files', { params: { path, query: { path: folder } }, signal })),
    read: (file) => ok(api.GET('/coding/workspaces/{id}/files/content', { params: { path, query: { path: file } } })),
    write: (body) => ok(api.PUT('/coding/workspaces/{id}/files/content', { params, body })),
    upload: (query, piece, signal) => ok(api.PUT('/coding/workspaces/{id}/files/raw', octets({ path, query }, piece, signal))),
    makeFolder: (body) => ok(api.POST('/coding/workspaces/{id}/files/mkdir', { params, body })),
    rename: (body) => ok(api.POST('/coding/workspaces/{id}/files/rename', { params, body })),
    move: (body) => ok(api.POST('/coding/workspaces/{id}/files/move', { params, body })),
    remove: (body) => ok(api.POST('/coding/workspaces/{id}/files/remove', { params, body })),
    chmod: (body) => ok(api.POST('/coding/workspaces/{id}/files/chmod', { params, body })),
    search: (folder, text, signal) => ok(api.GET('/coding/workspaces/{id}/files/search', { params: { path, query: { path: folder, text } }, signal })),
    archive: (body) => ok(api.POST('/coding/workspaces/{id}/files/archive', { params, body })),
    extract: (body) => ok(api.POST('/coding/workspaces/{id}/files/extract', { params, body })),
    trash: () => ok(api.GET('/coding/workspaces/{id}/files/trash', { params })),
    restore: (body) => ok(api.POST('/coding/workspaces/{id}/files/trash/restore', { params, body })),
    deleteTrash: (body) => ok(api.POST('/coding/workspaces/{id}/files/trash/delete', { params, body })),
    emptyTrash: () => ok(api.POST('/coding/workspaces/{id}/files/trash/empty', { params })),
  };
};
