// Shows the calls of the panel, see internal/jobs/push.go. It keeps no pages and answers no requests of them.
const pathOf = (page) => page.split('?')[0];
/** Only pages of this panel. */
const local = (page) => (typeof page === 'string' && new URL(page, self.location.origin).origin === self.location.origin ? page : '/');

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
        return pathname === pathOf(call.page) && (shown === null ? call.first === true : Number(shown) === Number(call.console));
      };
      if (windows.some(({ focused, url }) => focused && (call.quiet || (call.console && shows(url))))) return;
      await self.registration.showNotification(call.title, { body: call.text, tag: call.tag, renotify: true, icon: '/icons/app-192.png', data: { page: call.page, console: call.console } });
    })(),
  );
});
self.addEventListener('notificationclick', (event) => {
  event.notification.close();
  const { data } = event.notification;
  const page = local(data?.page);
  event.waitUntil(
    (async () => {
      const windows = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
      const same = windows.find((one) => new URL(one.url).pathname === pathOf(page));
      // An open page can switch to another console, but not to another job.
      if (!same || (page.includes('?') && !data.console)) return self.clients.openWindow(page);
      await same.focus();
      if (data.console) same.postMessage({ console: Number(data.console) });
    })(),
  );
});
