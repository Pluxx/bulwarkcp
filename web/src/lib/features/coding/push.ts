import { api, ok } from '#lib/api/client.ts';

const WORKER = '/sw.js';

/** Without a certificate that the browser trusts there are no service workers. On iPhones it needs the panel on the home screen. */
export const canPush = () => window.isSecureContext && 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window;

/** The CSP allows workers only from this policy (internal/webui/webui.go), and this only the one address. */
function trusted(): string {
  const types = (globalThis as { trustedTypes?: { createPolicy(name: string, rules: { createScriptURL(url: string): string }): { createScriptURL(url: string): unknown } } }).trustedTypes;
  policy ??= types?.createPolicy('bcp-push', { createScriptURL: () => WORKER });
  return (policy?.createScriptURL(WORKER) ?? WORKER) as string;
}
let policy: { createScriptURL(url: string): unknown } | undefined;

const subscription = async () => (await navigator.serviceWorker.getRegistration(WORKER))?.pushManager.getSubscription();
export const pushIsOn = async () => canPush() && Notification.permission === 'granted' && Boolean(await subscription());

const base64 = (data: ArrayBuffer | null) => btoa(String.fromCharCode(...new Uint8Array(data!))).replaceAll('+', '-').replaceAll('/', '_').replaceAll('=', '');

/** Call it right after a click: browsers ask the person only then. `text` is what every notification says. False if they said no. */
export async function startPush(text: string): Promise<boolean> {
  if ((await Notification.requestPermission()) !== 'granted') return false;
  const { key } = await ok(api.GET('/coding/notifications'));
  await navigator.serviceWorker.register(trusted());
  const { pushManager } = await navigator.serviceWorker.ready;
  await (await pushManager.getSubscription())?.unsubscribe(); // it may belong to another panel's key, as after a new installation
  await save(await pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key }), text);
  return true;
}

/** The server forgets a browser when its session ends, so every visit names it again. */
export async function renewPush(text: string): Promise<void> {
  const current = canPush() && Notification.permission === 'granted' ? await subscription() : undefined;
  if (current) await save(current, text);
}

const save = (one: PushSubscription, text: string) => ok(api.PUT('/coding/notifications', { body: { endpoint: one.endpoint, key: base64(one.getKey('p256dh')), auth: base64(one.getKey('auth')), text } }));

export async function endPush(): Promise<void> {
  await (await subscription())?.unsubscribe();
  await ok(api.DELETE('/coding/notifications'));
}
