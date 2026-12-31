import { api, ok } from '#lib/api/client.ts';
import { attempt } from '#lib/attempt.ts';
import { confirmAction } from '#lib/confirm.svelte.ts';
import { messages } from '#lib/i18n/index.ts';
import { keys } from '#lib/keys.ts';
import { maskEmails } from '#lib/mask.ts';
import { queryClient } from '#lib/query.ts';
import type { Card } from './board.ts';

const t = messages('coding.board.actions', {
  backTitle: 'Put “{title}” back to “To do”?', backStarted: 'Its console goes to sleep, and what runs in it ends. Files stay as the agent left them. The next start begins a new conversation.', backDone: 'You can start it again then, in a new conversation.', back: 'Put back',
  removeTitle: 'Delete the task “{title}”?', removeAny: 'Its text is lost. Files, branches and the issue or card it came from stay.', remove: 'Delete task',
  sleepTitle: 'Put this console to sleep?', sleepText: 'What runs in it ends now. Files stay, and the agent goes on with its conversation when you open it.', sleep: 'Put to sleep',
});

export const refreshBoard = () => Promise.all([keys.coding, keys.boards.all].map((queryKey) => queryClient.invalidateQueries({ queryKey })));

/** True when the person agreed and it worked. */
async function act(question: Parameters<typeof confirmAction>[0], work: () => Promise<unknown>): Promise<boolean> {
  if (!(await confirmAction(question)) || !(await attempt(work))) return false;
  await refreshBoard();
  return true;
}
const params = (id: number) => ({ params: { path: { id } } });

export const putBack = ({ id, title, state }: Card) =>
  act({ title: t('backTitle', { title: maskEmails(title) }), body: t(state === 'done' ? 'backDone' : 'backStarted'), action: t('back') }, () => ok(api.POST('/coding/cards/{id}/reopen', params(id))));
export const removeCard = ({ id, title }: Card) =>
  act({ title: t('removeTitle', { title: maskEmails(title) }), body: t('removeAny'), action: t('remove'), danger: true }, () => ok(api.DELETE('/coding/cards/{id}', params(id))));
export const sleepConsole = (id: number) => act({ title: t('sleepTitle'), body: t('sleepText'), action: t('sleep') }, () => ok(api.POST('/coding/consoles/{id}/sleep', params(id))));
