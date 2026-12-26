import { api, ApiError, ok } from '#lib/api/client.ts';
import { messages } from '#lib/i18n/index.ts';
import { keys } from '#lib/keys.ts';
import { queryClient } from '#lib/query.ts';
import { ensureIdentity } from '#lib/session.svelte.ts';
import { isOffline, Trial } from '#lib/trial.svelte.ts';
import { inputOf, sshOptions, type SshInput } from './ssh.ts';

const t = messages('ssh.result', {
  kept: 'The new SSH settings stay', back: 'The previous SSH settings are back', backText: 'Nobody confirmed the change in time.',
  lost: 'The server did not answer. If it took the change, it goes back by itself within two minutes.', gone: 'The server still does not answer. The previous SSH settings are back by now.',
  stuck: 'The previous SSH settings are not back yet. The panel goes on trying.',
});
const textOf = ({ port, root_login, password_login }: SshInput) => JSON.stringify([port, root_login, password_login]);

export const trial = new Trial({
  store: 'bcp.ssh-trial',
  seconds: 120,
  confirm: (confirm_token, signal) => ok(api.POST('/system/ssh/confirm', { body: { confirm_token }, signal })),
  async outcome(signal, wanted) {
    const now = await queryClient.fetchQuery({ queryKey: keys.ssh, queryFn: () => ok(api.GET('/system/ssh', { signal })), staleTime: 0, retry: false });
    return now.pending_until ? undefined : textOf(inputOf(now)) === wanted ? 'kept' : 'back';
  },
  texts: () => ({ kept: t('kept'), back: t('back'), backText: t('backText'), gone: t('gone'), stuck: t('stuck') }),
});

export async function tryChange(input: SshInput): Promise<void> {
  await ensureIdentity(); // so that the question takes nothing from the two minutes
  const sent = Date.now();
  try {
    const { confirm_token } = await ok(api.PUT('/system/ssh', { body: input }));
    trial.begin(sent, confirm_token, textOf(input));
  } catch (error) {
    if (!isOffline(error)) throw error;
    throw new ApiError(0, 'offline', t('lost'));
  }
  await queryClient.invalidateQueries({ queryKey: sshOptions().queryKey });
}
