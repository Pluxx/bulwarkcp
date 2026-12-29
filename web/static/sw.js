// Shows the calls of coding agents, see internal/jobs/coding_push.go. It keeps no pages and answers no requests of them.
const place = ({ workspace, console }) => `/coding/${Number(workspace)}?console=${Number(console)}`;

self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('push', (event) => {
  const call = event.data?.json();
  if (!call) return;
  event.waitUntil(
    (async () => {
      const windows = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
      // Somebody is looking at this very console.
      const shows = (url) => {
        const { pathname, searchParams } = new URL(url);
        const shown = searchParams.get('console');
        return pathname === place(call).split('?')[0] && (shown === null ? call.first === true : Number(shown) === Number(call.console));
      };
      if (windows.some(({ focused, url }) => focused && shows(url))) return;
      await self.registration.showNotification(call.title, { body: call.text, tag: `console-${Number(call.console)}`, renotify: true, icon: '/icons/app-192.png', data: { workspace: call.workspace, console: call.console } });
    })(),
  );
});
self.addEventListener('notificationclick', (event) => {
  event.notification.close();
  const { data } = event.notification;
  const url = data ? place(data) : '/coding';
  event.waitUntil(
    (async () => {
      const windows = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
      const same = windows.find((one) => new URL(one.url).pathname === url.split('?')[0]);
      if (!same) return self.clients.openWindow(url);
      await same.focus();
      same.postMessage({ console: Number(data?.console) });
    })(),
  );
});
