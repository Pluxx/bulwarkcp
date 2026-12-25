import { CancelledError } from './api/client.ts';

/** Passkeys need the JSON helpers of the browser (all current ones have them) and a secure origin. */
export const passkeysWork = () => typeof PublicKeyCredential !== 'undefined' && 'parseCreationOptionsFromJSON' in PublicKeyCredential;

/** Servers send the options bare or wrapped as {publicKey: …}. */
const unwrap = (options: Record<string, unknown>) => (options.publicKey ?? options) as never;

async function ask(call: () => Promise<Credential | null>): Promise<Record<string, unknown>> {
  try {
    const credential = await call();
    if (credential) return { ...(credential as PublicKeyCredential).toJSON() };
  } catch (error) {
    // Closed or timed out: browsers don't say which.
    if (!(error instanceof DOMException && ['NotAllowedError', 'AbortError'].includes(error.name))) throw error;
  }
  throw new CancelledError();
}

export function createPasskey(options: Record<string, unknown>) {
  return ask(() => navigator.credentials.create({ publicKey: PublicKeyCredential.parseCreationOptionsFromJSON(unwrap(options)) }));
}

export function usePasskey(options: Record<string, unknown>) {
  return ask(() => navigator.credentials.get({ publicKey: PublicKeyCredential.parseRequestOptionsFromJSON(unwrap(options)) }));
}
