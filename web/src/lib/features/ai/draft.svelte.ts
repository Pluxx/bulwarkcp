import { Draft } from '#lib/draft.svelte.ts';
import { placeOf, type AiProvider } from './providers.ts';

type Choice = { provider: string; consent: boolean };

/** The input of a form with a provider and the consent for it, which ends as soon as the data would go to another place. */
export class ConsentDraft<T extends Choice> extends Draft<T> {
  /** The consent was taken back while the form was open: say so. */
  withdrawn = $state(false);
  /** What the consent in the form is bound to. */
  #place: string;
  /** The server has a consent for its provider. */
  #agreed: boolean;

  constructor(fresh: T, providers: readonly AiProvider[]) {
    super(fresh);
    this.#place = placeOf(providers, fresh.provider);
    this.#agreed = fresh.consent;
  }

  /** Like `follow`. Another region or address ends also a consent that isn't saved yet. */
  update(fresh: T, providers: readonly AiProvider[]): void {
    const had = this.value.consent;
    this.follow(fresh);
    const place = placeOf(providers, this.value.provider);
    const moved = place !== this.#place;
    if (this.value.provider !== fresh.provider) this.value.consent &&= !moved;
    else if ((moved || this.#agreed) && !fresh.consent) this.adopt('consent', false);
    this.#place = place;
    this.#agreed = fresh.consent;
    this.withdrawn ||= had && !this.value.consent;
  }

  /** Another provider, with what belongs to it. Only the stored one can bring its consent along. */
  choose(next: Partial<T> & Choice, providers: readonly AiProvider[]): void {
    Object.assign(this.value, next);
    this.#place = placeOf(providers, next.provider);
    this.withdrawn = this.#agreed && !next.consent;
  }

  restart(providers: readonly AiProvider[]): void {
    this.reset();
    this.#place = placeOf(providers, this.value.provider);
    this.withdrawn = false;
  }

  override saved(sent = $state.snapshot(this.value) as T): void {
    super.saved(sent);
    this.#agreed = sent.consent;
    this.withdrawn = false;
  }
}
