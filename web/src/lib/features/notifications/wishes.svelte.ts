import { attempt } from '#lib/attempt.ts';
import { messages } from '#lib/i18n/index.ts';
import { session } from '#lib/session.svelte.ts';
import { canPush, endPush, NOTHING, pushIsOn, renewPush, startPush, storedWishes, storeWishes, type Topic, type Wishes } from './push.ts';

const t = messages('notifications.texts', { waiting: 'Waits for you', done: 'Finished', failed: 'Failed' });
const texts = () => ({ text: t('waiting'), done: t('done'), failed: t('failed') });

/** What this browser shows notifications of. */
class PushWishes {
  readonly possible = canPush();
  current = $state<Wishes>(NOTHING);
  busy = $state(false);
  denied = $state(false);
  #visited = false;

  /** Once per visit, as soon as the panel is open. */
  async visit(): Promise<void> {
    const user = session.user?.id;
    if (this.#visited || !this.possible || user === undefined) return;
    this.#visited = true;
    const wishes = storedWishes(user);
    if (!wishes || !(await pushIsOn())) return;
    this.current = wishes; // before the server knows: a click must build on them
    this.busy = true;
    try {
      await renewPush(wishes, texts());
    } finally {
      this.busy = false;
    }
  }

  /** Nothing is awaited before startPush: browsers ask for permission only right after a click. */
  async change(topic: Topic, wish: boolean): Promise<void> {
    const wishes = { ...this.current, [topic]: wish };
    const before = Object.values(this.current).some(Boolean);
    this.busy = true;
    await attempt(async () => {
      if (!Object.values(wishes).some(Boolean)) await endPush();
      else if (!(before && (await renewPush(wishes, texts()))) && !(await startPush(wishes, texts()))) {
        this.denied = true;
        return;
      }
      this.denied = false;
      this.current = wishes;
      storeWishes(session.user!.id, wishes);
    });
    this.busy = false;
  }
}
export const pushWishes = new PushWishes();
