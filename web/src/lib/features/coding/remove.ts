import { api, ok } from '#lib/api/client.ts';
import { attempt } from '#lib/attempt.ts';
import { confirmAction } from '#lib/confirm.svelte.ts';
import { messages } from '#lib/i18n/index.ts';
import { startJob } from '#lib/jobs.svelte.ts';
import type { Workspace } from './queries.ts';

const t = messages('coding.remove', { title: 'Delete the workspace {name}?', body: 'Its consoles end, and all files in it are deleted: projects, sign-ins and conversations. Backups of the panel don’t hold them, so push your work first.', action: 'Delete workspace' });

/** True when the deletion has started. */
export async function removeWorkspace({ id, name }: Workspace): Promise<boolean> {
  if (!(await confirmAction({ title: t('title', { name }), body: t('body'), action: t('action'), danger: true, typed: name }))) return false;
  return attempt(() => startJob(ok(api.DELETE('/coding/workspaces/{id}', { params: { path: { id } } }))));
}
