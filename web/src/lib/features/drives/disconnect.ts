import { api, ok } from '#lib/api/client.ts';
import { attempt } from '#lib/attempt.ts';
import { confirmAction } from '#lib/confirm.svelte.ts';
import { messages } from '#lib/i18n/index.ts';
import { keys } from '#lib/keys.ts';
import { queryClient } from '#lib/query.ts';
import { toast } from '#lib/toast.svelte.ts';
import type { Drive } from './drives.ts';

const t = messages('drives.disconnect', {
  title: 'Disconnect the drive “{name}”?', titleOf: 'Disconnect the drive of {email}?', gdrive: 'The panel deletes its access and takes it back at Google, too. The files in the drive and copies on this server stay.',
  onedrive: 'The panel deletes its access. Microsoft goes on listing the app until it is removed in the account there. The files in the drive and copies on this server stay.', action: 'Disconnect drive', done: 'Drive disconnected',
});

/** Of oneself by its name, of somebody else by the person. True when it is gone. */
export async function disconnect({ id, kind }: Pick<Drive, 'id' | 'kind'>, whose: { name: string } | { email: string }): Promise<boolean> {
  const title = 'name' in whose ? t('title', whose) : t('titleOf', whose);
  if (!(await confirmAction({ title, body: t(kind), action: t('action'), danger: true }))) return false;
  return attempt(async () => {
    await ok(api.DELETE('/drives/{id}', { params: { path: { id } } }));
    queryClient.removeQueries({ queryKey: keys.drives.files(id) });
    await queryClient.invalidateQueries({ queryKey: keys.drives.all });
    toast(t('done'), { type: 'success' });
  });
}
