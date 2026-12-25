import { tick } from 'svelte';

export type Confirmation = {
  title: string;
  /** What happens, in one or two sentences. */
  body: string;
  /** Label of the button, e.g. "Delete site". */
  action: string;
  danger?: boolean;
  /** Label of a second button that does something else. */
  other?: string;
  /** Text the person has to type first, usually the name of the object. */
  typed?: string;
};
export type Choice = 'action' | 'other' | undefined;

class Confirm {
  current = $state.raw<Confirmation>();
  /** The first one is on screen; the others wait for their turn. */
  readonly #queue: { question: Confirmation; answer: (choice: Choice) => void }[] = [];

  ask(question: Confirmation): Promise<Choice> {
    return new Promise((answer) => {
      this.#queue.push({ question, answer });
      if (this.#queue.length === 1) this.current = question;
    });
  }

  finish(choice?: Choice): void {
    if (!this.current) return;
    this.current = undefined;
    this.#queue.shift()?.answer(choice);
    // Only once the dialog is gone, so that the focus returns to the page in between.
    void tick().then(() => (this.current ??= this.#queue[0]?.question));
  }
}

export const confirm = new Confirm();
/** `if (await confirmAction({ title, body, action: 'Delete site', danger: true, typed: site.name })) …` */
export const confirmAction = async (question: Confirmation) => (await confirm.ask(question)) === 'action';
/** With `other`: which of the two it is. Undefined when cancelled. */
export const confirmChoice = (question: Confirmation & { other: string }) => confirm.ask(question);
