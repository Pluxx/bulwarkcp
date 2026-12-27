import { ApiError } from './api/client.ts';
import { errorText } from './toast.svelte.ts';

/**
 * State of one form: busy while it runs, errors at their field or, without a field, for the whole form.
 * `const form = new Form(async () => {…}); <form onsubmit={form.submit}> <Field error={form.field('email')}>`
 */
export class Form {
  busy = $state(false);
  message = $state<string>();
  #fields = $state.raw<Record<string, string>>({});
  readonly #run: () => Promise<unknown>;
  readonly #known: readonly string[] | undefined;

  /** `known`: names shown at a field; errors for any other name appear above the form. */
  constructor(run: () => Promise<unknown>, known?: readonly string[]) {
    this.#run = run;
    this.#known = known;
  }

  field(name: string): string | undefined {
    return this.#fields[name];
  }

  /** Reports problems found before sending; true when there are none. */
  check(problems: Record<string, string | false | undefined>): boolean {
    this.#fields = Object.fromEntries(Object.entries(problems).filter((entry): entry is [string, string] => Boolean(entry[1])));
    return Object.keys(this.#fields).length === 0;
  }

  clear(): void {
    this.message = undefined;
    this.#fields = {};
  }

  /** Shows an error of the server at its field or above the form. */
  fail(error: unknown): void {
    const text = errorText(error);
    const field = error instanceof ApiError ? error.field : undefined;
    if (text && field && (!this.#known || this.#known.includes(field))) this.#fields = { [field]: text };
    else this.message = text;
  }

  submit = async (event?: SubmitEvent): Promise<void> => {
    event?.preventDefault();
    if (this.busy) return;
    const element = event?.currentTarget instanceof HTMLFormElement ? event.currentTarget : undefined;
    this.busy = true;
    this.clear();
    try {
      await this.#run();
    } catch (error) {
      this.fail(error);
    } finally {
      this.busy = false;
    }
    if (Object.keys(this.#fields).length) setTimeout(() => element?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus());
  };
}
