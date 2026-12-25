/** Asks the person to confirm their identity. Calls that arrive while the dialog is open share its answer. */
class Reauth {
  open = $state(false);
  #pending: Promise<boolean> | undefined;
  #answer: ((confirmed: boolean) => void) | undefined;

  ask(): Promise<boolean> {
    this.#pending ??= new Promise((resolve) => {
      this.#answer = resolve;
      this.open = true;
    });
    return this.#pending;
  }

  finish(confirmed: boolean): void {
    this.open = false;
    this.#pending = undefined;
    this.#answer?.(confirmed);
    this.#answer = undefined;
  }
}

export const reauth = new Reauth();
export const confirmIdentity = () => reauth.ask();
