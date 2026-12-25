import { api, ok } from '#lib/api/client.ts';
import { setSession } from '#lib/session.svelte.ts';
import { usePasskey } from '#lib/webauthn.ts';

/** Signs in with a passkey: alone, or as the second factor after the password. */
export async function loginWithPasskey(): Promise<void> {
  const { options } = await ok(api.POST('/login/passkey/begin'));
  setSession(await ok(api.POST('/login/passkey/finish', { body: { response: await usePasskey(options) } })));
}
