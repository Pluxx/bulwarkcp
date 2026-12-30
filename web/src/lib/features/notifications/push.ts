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

const base64 = (data: ArrayBuffer | null) => btoa(String.fromCharCode(...new Uint8Array(data!))).replaceAll('+', '-').replaceAll('/', '_').replaceAll('=', '');

export type Topic = 'agents' | 'alerts' | 'jobs';
export type Wishes = Record<Topic, boolean>;
/** What the notifications say, in the language of this browser. */
export type Texts = { text: string; done: string; failed: string };
export const NOTHING: Wishes = { agents: false, alerts: false, jobs: false };

const STORE = 'bcp.push';
/** The wishes stay in the browser: the server forgets them when the session ends. Those of another person don't count. */
export function storedWishes(user: number): Wishes | undefined {
  try {
    const stored = localStorage.getItem(STORE);
    if (stored === null) return { ...NOTHING, agents: true }; // versions before 0.1.19 had only these and stored nothing
    const { user: of, ...wishes } = JSON.parse(stored) as Partial<Wishes> & { user?: number };
    return of === user ? { ...NOTHING, ...wishes } : undefined;
  } catch {
    return undefined;
  }
}
export function storeWishes(user: number, wishes: Wishes): void {
  try {
    localStorage.setItem(STORE, JSON.stringify({ user, ...wishes }));
  } catch {
    // storage blocked: lasts until the person signs out
  }
}

/** Call it right after a click: browsers ask the person only then. False if they said no. */
export async function startPush(wishes: Wishes, texts: Texts): Promise<boolean> {
  if ((await Notification.requestPermission()) !== 'granted') return false;
  const { key } = await ok(api.GET('/account/notifications'));
  await navigator.serviceWorker.register(trusted());
  const { pushManager } = await navigator.serviceWorker.ready;
  await (await pushManager.getSubscription())?.unsubscribe(); // it may belong to another panel's key, as after a new installation
  await save(await pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key }), wishes, texts);
  return true;
}

export const pushIsOn = async () => canPush() && Notification.permission === 'granted' && Boolean(await subscription());

/** Also for each visit: the server forgets a browser when its session ends. False if there is nothing to renew. */
export async function renewPush(wishes: Wishes, texts: Texts): Promise<boolean> {
  const current = (await pushIsOn()) ? await subscription() : undefined;
  if (current) await save(current, wishes, texts);
  return Boolean(current);
}

const save = (one: PushSubscription, wishes: Wishes, texts: Texts) =>
  ok(api.PUT('/account/notifications', { body: { endpoint: one.endpoint, key: base64(one.getKey('p256dh')), auth: base64(one.getKey('auth')), ...texts, ...wishes } }));

export async function endPush(): Promise<void> {
  await (await subscription())?.unsubscribe();
  await ok(api.DELETE('/account/notifications'));
}
