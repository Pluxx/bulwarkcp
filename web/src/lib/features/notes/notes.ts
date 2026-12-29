import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { keys } from '#lib/keys.ts';
import { queryClient } from '#lib/query.ts';

export type Kind = 'site' | 'stack';

export const notesOptions = (kind: Kind, id: number) => ({
  queryKey: kind === 'site' ? keys.sites.sub(id, 'notes') : keys.stacks.notes(id),
  queryFn: () => ok(kind === 'site' ? api.GET('/sites/{site_id}/notes', { params: { path: { site_id: id } } }) : api.GET('/stacks/{id}/notes', { params: { path: { id } } })),
});

export async function saveNotes(kind: Kind, id: number, body: Schemas['Notes']) {
  await ok(kind === 'site' ? api.PUT('/sites/{site_id}/notes', { params: { path: { site_id: id } }, body }) : api.PUT('/stacks/{id}/notes', { params: { path: { id } }, body }));
  await queryClient.invalidateQueries({ queryKey: kind === 'site' ? keys.sites.all : keys.stacks.all });
}

export async function saveFavourite(kind: Kind, id: number, favourite: boolean) {
  const body = { favourite };
  await ok(kind === 'site' ? api.PUT('/sites/{site_id}/favourite', { params: { path: { site_id: id } }, body }) : api.PUT('/stacks/{id}/favourite', { params: { path: { id } }, body }));
  await queryClient.invalidateQueries({ queryKey: kind === 'site' ? keys.sites.all : keys.stacks.list });
}

/** Words in a field, separated by commas or spaces. */
export const splitTags = (text: string): string[] => [...new Set(text.toLowerCase().split(/[\s,]+/).filter(Boolean))];

export const isTag = (tag: string) => /^[\p{L}\p{N}_-]{1,24}$/u.test(tag);

/** All tags of a list, for its filter. */
export const allTags = (rows: readonly { tags?: string[] }[]): string[] => [...new Set(rows.flatMap((row) => row.tags ?? []))].sort((a, b) => a.localeCompare(b));
