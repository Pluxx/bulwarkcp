import type { components } from '../src/lib/api/schema.d.ts';
import { find, MockError, startJob, type Call, type Handler } from './handlers.ts';
import { DAY, perWorld } from './shared.ts';
import { siteHandlers } from './sites.ts';

type S = components['schemas'];

/** Errors, slow pages, domains, previews, Composer and WordPress extensions of a site. */
const { get: errorsOf } = perWorld(({ now }): S['SiteErrors'] => ({
  checked_at: now() - 1500,
  errors: [
    { id: 1, kind: 'php', level: 'fatal', message: 'Uncaught TypeError: App\\Cart\\Total::add(): Argument #1 ($price) must be of type int, null given', place: 'src/Cart/Total.php:48', count: 212, first_at: now() - 8000, last_at: now() - 1600, state: 'open', since_deploy: true },
    { id: 2, kind: 'web', level: 'error', message: 'upstream timed out (110: Connection timed out) while reading response header from upstream', place: '/export/orders', count: 14, first_at: now() - 6 * DAY, last_at: now() - 9000, state: 'open', since_deploy: false },
    { id: 3, kind: 'php', level: 'warning', message: 'Undefined array key "…"', place: 'src/Controller/SearchController.php:112', count: 3840, first_at: now() - 20 * DAY, last_at: now() - 1700, state: 'open', since_deploy: false },
    { id: 4, kind: 'app', level: 'error', message: 'SQLSTATE[HY000] [2002] Connection refused', place: 'var/log/prod.log', count: 6, first_at: now() - 12 * DAY, last_at: now() - 12 * DAY, state: 'done', since_deploy: false },
  ],
}));
const { get: previewsOf } = perWorld(({ now }): S['Preview'][] => [
  { site_id: 901, name: 'shopfixmenu', branch: 'fix/menu', domain: 'fix-menu.preview.shop.example.com', state: 'active', pushed_at: now() - 7000, deleted_at: now() + 14 * DAY - 7000, password: 'vT7m-Qk2r-9sLd' },
  { site_id: 902, name: 'shopcheckout', branch: 'feature/new-checkout-with-a-long-name', domain: 'feature-new-checkout-with-a-long-name.preview.shop.example.com', state: 'failed', pushed_at: now() - 5 * DAY, deleted_at: now() + 9 * DAY, password: 'pZ4x-Wn8c-3fHb' },
]);
const { get: composerOf } = perWorld(({ now }): S['ComposerState'] => ({
  found: true, git: false, checked_at: now() - 5 * 3600,
  packages: [
    { name: 'doctrine/orm', current: '3.5.2', newest: '3.6.1', latest: '3.6.1' }, { name: 'symfony/http-foundation', current: '7.4.1', newest: '7.4.8', latest: '8.0.4' },
    { name: 'twig/twig', current: '3.21.1', newest: '3.22.0', latest: '3.22.0' }, { name: 'phpunit/phpunit', current: '12.5.1', newest: '12.5.1', latest: '13.0.2' },
  ],
}));
const { get: extensionsOf } = perWorld(({ now }): S['WordPressExtensions'] => ({
  version: '7.0.2', checked_at: now() - 9000,
  extensions: [
    { kind: 'plugin', slug: 'akismet', name: 'Akismet Anti-spam', version: '5.6', active: true, update: '', holes: 0 },
    { kind: 'plugin', slug: 'contact-form-7', name: 'Contact Form 7', version: '6.1.1', active: true, update: '6.1.4', holes: 1 },
    { kind: 'plugin', slug: 'old-gallery', name: 'Old Gallery', version: '1.9', active: false, update: '', holes: 1 },
    { kind: 'theme', slug: 'twentytwentyfive', name: 'Twenty Twenty-Five', version: '1.4', active: true, update: '', holes: 0 },
    { kind: 'theme', slug: 'twentytwentyfour', name: 'Twenty Twenty-Four', version: '1.3', active: false, update: '', holes: 0 },
  ],
}));

const domain = ({ world, params }: Call) => find(world.sites, params.site_id).config.domains[0]!;
/** The site announces the change, as the server does once a job is over. */
const job = ({ world, params }: Call, kind: string, title: string, done: () => void) => {
  const id = Number(params.site_id);
  return startJob(world, kind, title, { siteId: id, onDone: () => (done(), world.emit('site', { id }, id)) });
};

export const dailySiteHandlers = {
  listSiteErrors: ({ world, params }) => (params.site_id === '1' ? errorsOf(world) : { errors: [], checked_at: 0 }),
  readSiteErrors: (call) => job(call, 'site.errors', `Look for errors of ${domain(call)}`, () => (errorsOf(call.world).checked_at = call.world.now())),
  setSiteError: ({ world, params, body }) => void (find(errorsOf(world).errors, params.error_id).state = body.state),
  getSlowPages: ({ query }): S['SlowPages'] => {
    const week = query.get('hours') === '168';
    return { cut: week, pages: [{ path: '/search', count: week ? 9120 : 1310, avg_ms: 940, max_ms: 7210 }, { path: '/', count: week ? 48_000 : 6900, avg_ms: 84, max_ms: 1905 }, { path: '/export/orders', count: week ? 96 : 14, avg_ms: 18_420, max_ms: 60_003 }] };
  },
  checkSiteDomains({ world, params }): S['DomainReport'][] {
    const { config } = find(world.sites, params.site_id);
    const [main, ...others] = [...config.domains, ...config.redirect_domains];
    const fine: S['DomainReport'] = {
      domain: main!, addresses: ['203.0.113.10', '2001:db8::10'], points_here: true, certificate: 'valid', expires_at: world.now() + 62 * DAY,
      mail: [
        { kind: 'mx', state: 'ok', found: '10 mail.example.com', hint: '' }, { kind: 'spf', state: 'warning', found: 'v=spf1 mx +all', hint: 'spf_open' }, { kind: 'dkim', state: 'unknown', found: '', hint: 'dkim_unknown' },
        { kind: 'dmarc', state: 'missing', found: '', hint: 'no_dmarc' }, { kind: 'caa', state: 'ok', found: '0 issue "letsencrypt.org"', hint: '' },
      ],
    };
    return [fine, ...others.map((name): S['DomainReport'] => ({ domain: name, addresses: ['198.51.100.7'], points_here: false, certificate: 'mismatch', mail: [] }))];
  },
  listPreviews: ({ world, params }) => (params.site_id === '1' ? previewsOf(world) : []),
  createPreview(call) {
    const { branch } = call.body as S['PreviewCreate'];
    if (branch === 'gone') throw new MockError(422, 'invalid', 'The repository has no such branch.', 'branch');
    const { world } = call;
    return job(call, 'site.preview', `Deploy the branch ${branch}`, () => {
      const name = branch.toLowerCase().replace(/[^a-z0-9]+/g, '-');
      previewsOf(world).unshift({ site_id: world.id(), name: `shop${name.replaceAll('-', '')}`, branch, domain: `${name}.preview.shop.example.com`, state: 'active', pushed_at: world.now(), deleted_at: world.now() + 14 * DAY, password: 'mK3d-Rt6y-8wNa' });
    });
  },
  trashSite(call) {
    const previews = previewsOf(call.world);
    const at = previews.findIndex(({ site_id }) => String(site_id) === call.params.site_id);
    if (at < 0) return siteHandlers.trashSite(call);
    const [{ domain: gone }] = previews.splice(at, 1) as [S['Preview']];
    return startJob(call.world, 'site.trash', `Move to trash: ${gone}`, { onDone: () => call.world.emit('site', { id: 1 }, 1) });
  },
  /** Site 2 is a WordPress without Composer, site 6 comes from Git. */
  getComposer: ({ world, params }): S['ComposerState'] => (params.site_id === '2' ? { found: false, git: false, packages: [], checked_at: composerOf(world).checked_at } : params.site_id === '5' ? { found: false, git: false, packages: [], checked_at: 0 } : { ...composerOf(world), git: params.site_id === '6' }),
  updateComposer(call) {
    const { install } = call.body as S['ComposerInput'];
    return job(call, 'site.composer', `${install ? 'Update' : 'Look at'} the Composer packages of ${domain(call)}`, () => {
      const state = composerOf(call.world);
      state.checked_at = call.world.now();
      if (install) state.packages = state.packages.map((one) => ({ ...one, current: one.newest })).filter(({ current, latest }) => current !== latest);
    });
  },
  listWordPressExtensions: ({ world }) => extensionsOf(world),
  changeWordPressExtension(call) {
    const { action, slug } = call.body as S['WordPressExtensionChange'];
    const state = extensionsOf(call.world);
    const one = state.extensions.find((extension) => extension.slug === slug);
    if (action !== 'look' && !one) throw new MockError(404, 'not_found', 'Not found.');
    return job(call, 'site.wordpress_extension', `${{ look: 'Look at the plugins of', activate: 'Switch on', deactivate: 'Switch off', delete: 'Delete' }[action]} ${one?.name ?? domain(call)}`, () => {
      state.checked_at = call.world.now();
      if (action === 'delete') state.extensions = state.extensions.filter((extension) => extension !== one);
      else if (one) one.active = action === 'activate';
    });
  },
} satisfies Record<string, Handler>;
