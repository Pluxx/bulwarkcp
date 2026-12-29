import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { attempt } from '#lib/attempt.ts';
import { confirmAction } from '#lib/confirm.svelte.ts';
import { messages } from '#lib/i18n/index.ts';
import { jobOver, startJob } from '#lib/jobs.svelte.ts';
import { keys } from '#lib/keys.ts';
import { queryClient } from '#lib/query.ts';
import { stackPlanOptions, type Stack } from './stack.ts';

const t = messages('docker.appUpdate', {
  title: 'Update {name} to {version}?', action: 'Update',
  saved: 'The stack is backed up first. If the new version does not run, the previous one comes back with its data. The app is interrupted meanwhile.',
  unsaved: 'This stack has no backup plan, so no backup is made first. If the new version does not run, the previous one comes back, but it may not understand data that the new one has changed. The app is interrupted meanwhile.',
  big: 'This is a big step. Read the release notes of the app first.',
});

/** Says before whether there will be a backup to go back to. */
export const updateApp = ({ id, name }: Pick<Stack, 'id' | 'name'>, update: Schemas['StackAppUpdate']) => attempt(async () => {
  const plan = await queryClient.fetchQuery(stackPlanOptions(id));
  const body = [!update.small && t('big'), t(plan ? 'saved' : 'unsaved')].filter(Boolean).join(' ');
  if (!(await confirmAction({ title: t('title', { name, version: update.to }), body, action: t('action') }))) return;
  await jobOver(await startJob(ok(api.POST('/stacks/{id}/app/update', { params: { path: { id } } })), { log: true }));
  await queryClient.invalidateQueries({ queryKey: keys.stacks.all });
});

export const setAutoUpdate = (id: number, body: Schemas['StackAutoUpdate']) => attempt(async () => {
  await ok(api.PUT('/stacks/{id}/app/auto-update', { params: { path: { id } }, body }));
  await queryClient.invalidateQueries({ queryKey: keys.stacks.all });
});
