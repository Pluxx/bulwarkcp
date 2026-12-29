import { api, ok } from '#lib/api/client.ts';
import { attempt } from '#lib/attempt.ts';
import { confirmAction } from '#lib/confirm.svelte.ts';
import { messages } from '#lib/i18n/index.ts';
import { jobOver, startJob } from '#lib/jobs.svelte.ts';
import { keys } from '#lib/keys.ts';
import { queryClient } from '#lib/query.ts';
import type { Stack } from './stack.ts';

const t = messages('docker.cleanup', {
  title: 'Clean up {name}?', action: 'Clean up', body: 'Images that no container of the stack uses and the build cache are deleted. Volumes and your data stay. A deleted image is downloaded or built again when it is needed.',
});

export const diskTotal = (disk: NonNullable<Stack['disk']>) => disk.volumes + disk.images + disk.project;
const refresh = () => queryClient.invalidateQueries({ queryKey: keys.stacks.all });

export const measureDisk = (id: number) => attempt(async () => {
  await jobOver(await startJob(ok(api.POST('/stacks/{id}/disk', { params: { path: { id } } }))));
  await refresh();
});

export const cleanUp = ({ id, name }: Pick<Stack, 'id' | 'name'>) => attempt(async () => {
  if (!(await confirmAction({ title: t('title', { name }), body: t('body'), action: t('action') }))) return;
  await jobOver(await startJob(ok(api.POST('/stacks/{id}/cleanup', { params: { path: { id } } })), { log: true }));
  await refresh();
});
