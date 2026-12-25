import { toastError } from './toast.svelte.ts';

/** Runs an action outside a form: an error becomes a toast. True when it worked. */
export async function attempt(work: () => Promise<unknown>): Promise<boolean> {
  try {
    await work();
    return true;
  } catch (error) {
    toastError(error);
    return false;
  }
}
