import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { attempt } from '#lib/attempt.ts';
import { confirmAction } from '#lib/confirm.svelte.ts';
import { messages } from '#lib/i18n/index.ts';
import { jobOver, startJob } from '#lib/jobs.svelte.ts';
import { keys } from '#lib/keys.ts';
import { queryClient } from '#lib/query.ts';
import { stackPlanOptions, type Stack } from './stack.ts';

export type StackImage = Schemas['StackImage'];
const t = messages('docker.update', {
  title: 'Update the images of {name}?', action: 'Update images',
  saved: 'The stack is backed up first and then starts with the newest images. If a container does not run, the previous images come back. The service is interrupted meanwhile.',
  unsaved: 'This stack has no backup target, so no backup is made first. It starts with the newest images. If a container does not run, the previous images come back. The service is interrupted meanwhile.',
});

export const stackImagesOptions = (id: number) => ({ queryKey: keys.stacks.images(id), queryFn: () => ok(api.GET('/stacks/{id}/images', { params: { path: { id } } })) });
const refresh = (id: number) => queryClient.invalidateQueries({ queryKey: keys.stacks.images(id) });

export const checkImages = (id: number) => attempt(async () => {
  await jobOver(await startJob(ok(api.POST('/stacks/{id}/images', { params: { path: { id } } }))));
  await refresh(id);
});

/** Says before whether there will be a backup to go back to. */
export const updateImages = ({ id, name }: Pick<Stack, 'id' | 'name'>) => attempt(async () => {
  const plan = await queryClient.fetchQuery(stackPlanOptions(id));
  if (!(await confirmAction({ title: t('title', { name }), body: t(plan ? 'saved' : 'unsaved'), action: t('action') }))) return;
  await jobOver(await startJob(ok(api.POST('/stacks/{id}/images/update', { params: { path: { id } } })), { log: true }));
  await refresh(id);
});
