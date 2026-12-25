import { api, ok } from '#lib/api/client.ts';
import { createPasskey } from '#lib/webauthn.ts';

export async function addPasskey(name: string): Promise<void> {
  const { options } = await ok(api.POST('/account/passkeys/begin'));
  await ok(api.POST('/account/passkeys/finish', { body: { response: await createPasskey(options), name } }));
}
