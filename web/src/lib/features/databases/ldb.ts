import { api, ApiError, CancelledError, ok } from '#lib/api/client.ts';
import { messages } from '#lib/i18n/index.ts';
import { confirmIdentity } from '#lib/reauth.svelte.ts';
import { identityConfirmed } from '#lib/session.svelte.ts';

const t = messages('databases.ldb', { opening: 'Opening LDB…', blocked: 'The browser blocked the new tab. Allow pop-ups for this page and try again.' });

/**
 * Signs in to LDB in a new tab. The token travels as a form field, so it never shows up in an address, history or log.
 * The tab opens before the request, because browsers block one that opens later, but after the question for the password, which
 * it would cover.
 */
export async function openInLdb(id: number): Promise<void> {
  if (!identityConfirmed() && !(await confirmIdentity())) throw new CancelledError();
  const tab = window.open('', '_blank');
  if (!tab) throw new ApiError(0, 'popup_blocked', t('blocked'));
  tab.opener = null;
  tab.document.title = t('opening');
  try {
    const { url, token } = await ok(api.POST('/databases/{id}/ldb', { params: { path: { id } } }));
    const form = Object.assign(tab.document.createElement('form'), { method: 'post', action: url });
    form.append(Object.assign(tab.document.createElement('input'), { type: 'hidden', name: 'token', value: token }));
    tab.document.body.append(form);
    form.submit();
  } catch (error) {
    tab.close();
    throw error;
  }
}
