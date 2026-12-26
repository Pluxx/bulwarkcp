import { api, ApiError, ok } from '#lib/api/client.ts';
import { messages } from '#lib/i18n/index.ts';
import { keys } from '#lib/keys.ts';
import { queryClient } from '#lib/query.ts';
import { isOffline, Trial } from '#lib/trial.svelte.ts';
import type { Firewall } from './rules.ts';

const t = messages('firewall.trial.result', {
  kept: 'The new firewall rules stay', back: 'The previous firewall rules are back', backText: 'Nobody confirmed the change in time. Your rules are still in the list: change them and apply again.',
  lost: 'The server did not answer. If it took the new rules, it goes back to the previous ones by itself within a minute.', gone: 'The server still does not answer. The previous rules are back by now, so the firewall is probably not the reason.',
});

export const trial = new Trial({
  store: 'bcp.firewall-trial',
  seconds: 60,
  confirm: (token, signal) => ok(api.POST('/firewall/confirm', { body: { token }, signal })),
  async outcome(signal) {
    const now = await queryClient.fetchQuery({ queryKey: keys.firewall, queryFn: () => ok(api.GET('/firewall', { signal })), staleTime: 0, retry: false });
    return now.pending ? undefined : now.changed ? 'back' : 'kept';
  },
  texts: () => ({ kept: t('kept'), back: t('back'), backText: t('backText'), gone: t('gone') }),
});

/** Puts the rules of the list on trial. */
export async function applyRules(): Promise<void> {
  const sent = Date.now();
  let firewall: Firewall;
  try {
    firewall = await ok(api.POST('/firewall/apply'));
  } catch (error) {
    if (!isOffline(error)) throw error;
    throw new ApiError(0, 'offline', t('lost'));
  }
  queryClient.setQueryData(keys.firewall, firewall);
  trial.begin(sent, firewall.confirm_token);
}
/** Without a time the server only says that a trial runs. */
export const resumeTrial = ({ pending, revert_at }: Firewall) => trial.resume(pending ? revert_at || 1 : 0);
