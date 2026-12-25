import { beforeNavigate, goto } from '$app/navigation';
import { confirm, type Choice, type Confirmation } from '#lib/confirm.svelte.ts';
import { messages } from '#lib/i18n/index.ts';

const t = messages('sites.leave', { title: 'Leave without saving?', action: 'Discard changes' });

/** Asks before a navigation throws away work. Call it while a component is set up. `reason` is undefined when nothing would be lost.
 * `before` does what the answer needs first and can still stop the navigation. */
export function guardLeave(reason: (to: URL | undefined) => string | undefined, words?: Partial<Confirmation>, before?: (choice: Choice) => Promise<boolean>): void {
  let agreed = false;
  /** Where to go once the open question is answered: the last wish counts, and there is only one question. */
  let wish: URL | undefined;
  beforeNavigate(({ cancel, to, willUnload }) => {
    const body = reason(to?.url);
    if (agreed || !body) return;
    cancel();
    if (willUnload || !to) return; // the browser asks by itself
    const asking = wish !== undefined;
    wish = to.url;
    if (asking) return;
    void confirm.ask({ title: t('title'), action: t('action'), danger: true, ...words, body }).then(async (choice) => {
      const url = wish!;
      wish = undefined;
      if (!choice || (before && !(await before(choice)))) return;
      agreed = true;
      await goto(url).finally(() => (agreed = false));
    });
  });
}
