import { api, ok } from '#lib/api/client.ts';
import { attempt } from '#lib/attempt.ts';
import { confirmAction } from '#lib/confirm.svelte.ts';
import { messages } from '#lib/i18n/index.ts';
import { startJob } from '#lib/jobs.svelte.ts';

const t = messages('certificates.https', {
  off: 'Switch off HTTPS', stop: 'Stop trying',
  offTitle: 'Switch off HTTPS for {site}?', offBody: 'The site is then only reachable over HTTP: passwords and forms travel unencrypted. Browsers that remember HTTPS for this site can’t open it any more. The certificate stays under Certificates until you delete it.',
  stopTitle: 'Stop requesting a certificate for {site}?', stopBody: 'The site stays reachable over HTTP, unencrypted. You can request a certificate again at any time.',
});

type Kept = { not_after: number };
/** A certificate that never worked is only given up. */
export const offLabel = ({ not_after }: Kept): string => t(not_after ? 'off' : 'stop');

export async function switchOffHttps(site: { id: number; name: string }, { not_after }: Kept): Promise<void> {
  const words = not_after ? { title: t('offTitle', { site: site.name }), body: t('offBody') } : { title: t('stopTitle', { site: site.name }), body: t('stopBody') };
  if (!(await confirmAction({ ...words, action: offLabel({ not_after }), danger: true }))) return;
  await attempt(() => startJob(ok(api.DELETE('/sites/{site_id}/certificate', { params: { path: { site_id: site.id } } }))));
}
