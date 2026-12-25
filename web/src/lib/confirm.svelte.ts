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
  #answer: ((choice: Choice) => void) | undefined;

  ask(question: Confirmation): Promise<Choice> {
    this.finish();
    return new Promise((resolve) => {
      this.#answer = resolve;
      this.current = question;
    });
  }

  finish(choice?: Choice): void {
    this.current = undefined;
    this.#answer?.(choice);
    this.#answer = undefined;
  }
}

export const confirm = new Confirm();
/** `if (await confirmAction({ title, body, action: 'Delete site', danger: true, typed: site.name })) …` */
export const confirmAction = async (question: Confirmation) => (await confirm.ask(question)) === 'action';
/** With `other`: which of the two it is. Undefined when cancelled. */
export const confirmChoice = (question: Confirmation & { other: string }) => confirm.ask(question);
