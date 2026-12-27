<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { tick, untrack } from 'svelte';
  import { api, ApiError, ok } from '#lib/api/client.ts';
  import { systemOptions } from '#lib/features/system/queries.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { allowed, can, feature, isCustomer } from '#lib/session.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import DraftBox from '#lib/features/assistant/DraftBox.svelte';
  import CodeEditor from '#lib/ui/CodeEditor.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubTabs from '#lib/ui/SubTabs.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import HistoryList from '#lib/features/history/HistoryList.svelte';
  import { refreshSite } from '../actions.ts';
  import { guardLeave } from '../leave.ts';
  import { hasProcess, openSite, uncovered } from '../site.ts';
  import SiteNotice from '../SiteNotice.svelte';
  import BasicAuth from './BasicAuth.svelte';
  import DangerZone from './DangerZone.svelte';
  import DomainCheck from './DomainCheck.svelte';
  import ErrorPages from './ErrorPages.svelte';
  import { fieldInDraft, fillSuggested, isChanged, isSuggested, MAX_WORKERS, problemsOf, RANGES, sameConfig, toConfig, toDraft, type RangeField } from './form.ts';
  import PhpMore from './PhpMore.svelte';
  import PhpRuntime from './PhpRuntime.svelte';
  import LinesField from './LinesField.svelte';
  import PreviewDialog from './PreviewDialog.svelte';
  import RedirectList from './RedirectList.svelte';
  import Speed from './Speed.svelte';
  import WorkerList from './WorkerList.svelte';

  const t = messages('sites.settings', {
    unsaved: 'You have unsaved changes', again: 'Nothing changed. You can apply the same settings again.', apply: 'Apply again', save: 'Save changes', preview: 'Preview changes', discard: 'Discard', leave: 'Your changes to the settings are not saved and would be lost.',
    elsewhere: 'The settings were changed elsewhere since you started editing. Saving would overwrite that.', reload: 'Load the current settings',
    domains: 'Domains', domainsText: 'Under which names the site is reachable', names: 'Domains of this site', namesHelp: 'One per line, without https://. The first one is the main address.', redirectNames: 'Domains that lead to the main address', redirectNamesHelp: 'One per line, e.g. www.example.com. Visitors are sent on to the first domain.',
    uncovered: 'The certificate does not cover {names}. Browsers will warn visitors there.', getCertificate: 'Get a new certificate', https: 'Always use HTTPS', httpsHelp: 'Visitors who come over plain HTTP are sent to the encrypted address.', hsts: 'Browsers remember to use HTTPS only', hstsHelp: 'Called HSTS. Only switch it on if the site will keep its certificate: for months, browsers refuse to open it without one.', noCertificate: 'Both take effect once the site has a certificate.',
    runtime: 'Runtime', runtimeText: 'How the site runs', version: 'PHP version', otherVersion: 'Install another version', docroot: 'Public folder', docrootHelp: 'Inside the site’s files. Only this folder is served; “.” serves everything.', front: 'Send all requests without a file to index.php', frontHelp: 'Needed by WordPress, Laravel, Symfony, TYPO3 and most other systems.',
    phpMemory: 'Memory per request (MB)', upload: 'Largest upload (MB)', time: 'Longest run time (seconds)', children: 'Requests at the same time', childrenHelp: 'More need more memory.', errors: 'Show PHP errors to visitors', errorsHelp: 'Only for development: errors can reveal passwords and paths.',
    mail: 'May send mail', mailUse: 'Through the mail provider of this server. The site never learns its password. A customer’s site without a certificate of its own sends from the configured sender, and answers go to the site’s address.',
    command: 'Start command', commandHelp: 'Runs in the site’s files without a shell, e.g. node server.js', port: 'Port', portHelp: 'The app has to listen here on 127.0.0.1. It also finds the number in the variable PORT.', proxyPort: 'Requests are passed on to this port on 127.0.0.1.',
    limits: 'Limits', limitsText: 'At most {memory} memory, {cpu} % processor, {tasks} processes', limitsLocked: 'Only an admin can change this, because it takes memory and processor time from all other sites.', memory: 'Memory (MB)', memoryHelp: 'Above it, the site’s processes are ended.', cpu: 'Processor (%)', cpuHelp: '100 is one full core.', tasks: 'Processes and threads', suggested: 'Sensible for one busy site on this server: {memory} memory and {cpu} % processor.', suggestedPhp: 'Sensible for one busy site on this server: {memory} memory, {cpu} % processor and {count} requests at the same time.', fill: 'Fill in',
    caches: 'Caches', cachesText: 'On: {names}', cachesOff: 'Fast storage in memory, only for this site. Off', redis: 'Redis', redisHelp: 'Your app finds it through the variable REDIS_SOCKET.', memcached: 'Memcached', memcachedHelp: 'Your app finds it through the variable MEMCACHED_SOCKET.', size: 'Memory (MB)',
    tabs: 'Parts of the settings', speed: 'Speed', danger: 'Danger zone', history: 'History', access: 'Access', accessText: 'Who may open the site', allow: 'Only these addresses may visit', allowHelp: 'One IP address or network per line. Empty means everyone.', deny: 'Blocked addresses', denyHelp: 'One IP address or network per line, e.g. 203.0.113.0/24.', rate: 'Requests per second and visitor', signIn: 'Sign-in pages', signInText: 'Programs that guess passwords send the sign-in form again and again. Opening the page doesn’t count.', loginLimit: 'Attempts per minute and visitor', loginLimitHelp: '10 suits most sites, 0 means no limit. Behind a proxy such as Cloudflare many visitors share one address: choose more there.', loginPaths: 'Paths that the forms are sent to', loginPathsHelp: 'One per line. WordPress: /wp-login.php and /xmlrpc.php, TYPO3: /typo3/login, Drupal: /user/login, Symfony: mostly /login.', perVisitor: 'PHP requests at the same time per visitor', perVisitorHelp: 'Keeps one address from using all of PHP. 0 means automatic: 100, or more if PHP answers many requests at the same time. Images and other files don’t count.', rateHelp: 'Slows down attacks and bots. 0 means no limit; 20 suits most sites. Short peaks are allowed.', hotlink: 'Keep other sites from embedding your images and videos',
    protect: 'Maintenance and protection', maintenance: 'Maintenance mode', maintenanceHelp: 'Visitors see a maintenance page. Files, SFTP and scheduled commands keep working.', lock: 'Lock the code', lockHelp: 'The running site can no longer change its own files, so a break-in cannot plant code. You, deploys, SFTP and scheduled commands still can. Updates from inside the site, as in WordPress, do not work while it is on.', writable: 'Folders the site may still write to', writableHelp: 'One per line, e.g. public/uploads or var.',
    errorPages: 'Own error pages', errorPagesText: 'Files of the site that visitors see instead of the plain message', workers: 'Permanent commands', workersOff: 'Commands that run all the time, such as the consumer of a queue. None', workersOn: 'Run all the time: {names}', protectedTitle: 'Where the password is asked for', protected: 'Only below these paths', protectedHelp: 'One per line, e.g. /admin. Empty means the whole site. Needs a login below.', protectedGap: 'This protects the addresses below these paths, not other addresses that an app gives to the same content, such as /?page_id=5. Only a password for the whole site has no such gap.',
    redirects: 'Redirects', redirectsText: 'Send visitors from an old address to a new one', snippet: 'Own nginx rules', snippetText: 'For experts: added to the web server configuration of this site', snippetSet: 'One line is added to the web server configuration of this site|{count} lines are added to the web server configuration of this site', snippetHelp: 'Only rules that cannot harm other sites are accepted, such as add_header, location, rewrite, return and expires. The preview shows where they end up. To block a PHP file, use location ~ "^/name\\.php(?:/|$)", because location = /name.php leaves /name.php/ open.', snippetLabel: 'nginx rules of this site',
  });
  const open = openSite();
  const site = $derived(open());
  const { id } = open();
  let base = $state.raw(open().config);
  let draft = $state(toDraft(open().config));
  let previewing = $state(false);
  const kind = $derived(site.config.kind);
  const locked = $derived(!can('admin'));
  /** What runs, the caches and the nginx rules are for admins: read-only for customers, or not shown. */
  const customer = isCustomer();
  const dirty = $derived(isChanged(draft, base));
  const elsewhere = $derived(dirty && !sameConfig(site.config, base));
  guardLeave(() => (dirty ? t('leave') : undefined));

  // Follows the server as long as nobody is editing.
  $effect.pre(() => {
    if (!dirty && !sameConfig(site.config, base)) reset();
  });
  function reset() {
    base = site.config;
    draft = toDraft(site.config);
  }

  const system = createQuery(() => ({ ...systemOptions(), enabled: kind === 'php' || (kind === 'app' && !locked) }));
  const versions = $derived([...new Set([...(system.data?.php_versions ?? []), ...(base.php.runtime === 'frankenphp' ? [] : [base.php_version])])].filter(Boolean).sort((a, b) => b.localeCompare(a, undefined, { numeric: true })));
  const config = $derived(toConfig(draft, site.config.basic_auth_users));
  const missing = $derived(site.certificate?.not_after ? uncovered([...config.domains, ...config.redirect_domains], site.certificate.domains) : []);

  const FIELDS = [...Object.keys(RANGES), 'domains', 'redirect_domains', 'php_version', 'php.runtime', 'php.worker_script', 'php.timezone', 'php.opcache', 'mail', 'command', 'docroot', 'writable_paths', 'login_paths', 'allow_ips', 'deny_ips', 'snippet', 'performance', 'page_cache', 'page_cache.exclude', 'protected_paths', 'error_pages', 'workers', ...Array.from({ length: 6 }, (_, i) => [`error_pages.${i}.code`, `error_pages.${i}.path`]).flat(), ...Array.from({ length: MAX_WORKERS }, (_, i) => ['name', 'command', 'count', 'memory_mb', 'max_hours'].map((part) => `workers.${i}.${part}`)).flat(), ...Array.from({ length: 500 }, (_, i) => [`redirects.${i}.from`, `redirects.${i}.to`]).flat()];
  const check = () => form.check(problemsOf(draft, site.config.basic_auth_users));
  const form = new Form(async () => {
    if (!check()) return;
    await send();
  }, FIELDS);
  /** The field somebody was in last. The save bar disappears with its buttons, so the focus goes back there. */
  let lastField: HTMLElement | undefined;
  const noteField = ({ target }: FocusEvent) => target instanceof HTMLElement && !target.closest('[data-bar]') && (lastField = target);
  async function backToField() {
    await tick();
    if (!document.activeElement || document.activeElement === document.body) (lastField?.isConnected ? lastField : element.querySelector<HTMLElement>('input, textarea'))?.focus({ preventScroll: true });
  }
  async function send() {
    const sent = config;
    try {
      await startJob(ok(api.PUT('/sites/{site_id}', { params: { path: { site_id: id } }, body: { config: sent } })));
    } catch (error) {
      if (error instanceof ApiError && error.field) throw new ApiError(error.status, error.code, error.message, fieldInDraft(draft, error.field));
      throw error;
    }
    await refreshSite(id); // first, or the form would follow the old settings again
    base = sent;
    draft = toDraft(sent);
    void backToField();
  }
  type Tab = keyof typeof TABS | 'history' | 'danger';
  /** The parts of the page, with the start of the names of their fields. */
  const TABS = { domains: ['domains', 'redirect', 'error_pages'], runtime: ['php.', 'php_version', 'command', 'docroot', 'port', 'limits.', 'redis_mb', 'memcached_mb', 'workers'], speed: ['performance', 'page_cache'], access: ['allow_ips', 'deny_ips', 'rate_limit', 'login_', 'php_per_visitor', 'writable_paths', 'protected_paths'], rules: ['snippet'] };
  const tabs: Tab[] = [...(Object.keys(TABS) as (keyof typeof TABS)[]).filter((id) => !(customer && id === 'rules') && !(kind === 'static' && id === 'speed') && !(id === 'runtime' && open().container_app)), ...(allowed('listRevisions') ? (['history'] as const) : []), ...(allowed('trashSite') || allowed('suspendSite') ? (['danger'] as const) : [])];
  let opened = $state<Tab>();
  /** A tab opens when one of its fields has an error and the open one has none. */
  $effect(() => {
    const wrong = (Object.keys(TABS) as (keyof typeof TABS)[]).filter((id) => invalid(...TABS[id]));
    untrack(() => {
      if (wrong.length && !wrong.some((id) => id === (opened ?? 'domains'))) opened = wrong[0];
    });
  });
  /** A folded section opens when one of its fields has an error. */
  const invalid = (...names: string[]) => FIELDS.some((field) => names.some((name) => field.startsWith(name)) && form.field(field));
  const suggested = $derived(locked ? undefined : system.data?.suggested_limits);
  /** The button is gone once the fields say the same, so the focus moves on to them. */
  async function fill() {
    if (suggested) fillSuggested(draft, suggested);
    await tick();
    element.querySelector<HTMLElement>('[data-limits] input')?.focus();
  }
  const caches = $derived([draft.redis_mb && t('redis'), draft.memcached_mb && t('memcached')].filter(Boolean).join(', '));
  const workerNames = $derived(draft.workers.map(({ name }) => name).filter(Boolean).join(', '));
  const rules = $derived(draft.snippet.split('\n').filter((line) => line.trim()).length);
  let element: HTMLFormElement;
  async function preview() {
    form.message = undefined;
    if (check()) previewing = true;
    else setTimeout(() => element.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus());
  }
  /** The dialog closes first, so an error shows up at its field. */
  function saveFromPreview() {
    previewing = false;
    void form.submit();
  }
  function previewFailed(error: unknown) {
    previewing = false;
    const field = error instanceof ApiError && error.field ? fieldInDraft(draft, error.field) : undefined;
    if (field && FIELDS.includes(field)) form.check({ [field]: (error as Error).message });
    else form.message = (error as Error).message;
  }
</script>

{#snippet amount(label: string, field: RangeField, get: () => number, set: (value: number) => void, help?: string, readonly = false)}
  <TextField {label} {help} type="number" step="1" min={RANGES[field][0]} max={RANGES[field][1]} inputmode="numeric" {readonly} bind:value={get, (value) => set(value as number)} error={form.field(field)} />
{/snippet}
{#snippet cache(label: string, help: string, field: 'redis_mb' | 'memcached_mb')}
  <div class="grid content-start gap-2">
    <Checkbox {label} {help} disabled={locked} bind:checked={() => draft[field] !== 0, (on) => (draft[field] = on ? 64 : 0)} />
    {#if draft[field] !== 0}<div class="ms-6 max-w-40">{@render amount(t('size'), field, () => draft[field], (value) => (draft[field] = value), undefined, locked)}</div>{/if}
  </div>
{/snippet}

<SiteNotice {site} />
<SubTabs label={t('tabs')} items={tabs.map((id) => ({ id, label: id === 'rules' ? t('snippet') : t(id) }))} bind:current={opened}>
  {#snippet children(tab)}
    <form class="grid max-w-4xl gap-4 [&_:is(input,select,textarea,button)]:scroll-mb-24" novalidate onsubmit={form.submit} onfocusin={noteField} bind:this={element}>
      {#if tab === 'domains'}
        <Section title={t('domains')} text={t('domainsText')}>
          <div class="grid gap-4 p-4">
            <div class="grid gap-4 md:grid-cols-2">
              <LinesField label={t('names')} help={t('namesHelp')} bind:value={draft.domains} required error={form.field('domains')} />
              <LinesField label={t('redirectNames')} help={t('redirectNamesHelp')} bind:value={draft.redirect_domains} error={form.field('redirect_domains')} />
            </div>
            {#if missing.length}<Notice type="warning">{t('uncovered', { names: missing.join(', ') })} <a class="link" href="/certificates?request={id}">{t('getCertificate')}</a></Notice>{/if}
            <Checkbox label={t('https')} help={t('httpsHelp')} bind:checked={draft.https_redirect} />
            <Checkbox label={t('hsts')} help={t('hstsHelp')} bind:checked={draft.hsts} />
            {#if !site.certificate?.not_after}<p class="text-xs text-muted">{t('noCertificate')}</p>{/if}
          </div>
        </Section>
        <Section title={t('redirects')} text={t('redirectsText')}><RedirectList bind:redirects={draft.redirects} error={(name) => form.field(name)} /></Section>
        {#if kind === 'php' || kind === 'static'}<Section title={t('errorPages')} text={t('errorPagesText')}><ErrorPages bind:pages={draft.error_pages} error={(name) => form.field(name)} /></Section>{/if}
        {#if allowed('checkSiteDomains')}<DomainCheck {id} />{/if}
      {:else if tab === 'runtime'}
        <Section title={t('runtime')} text={t('runtimeText')}>
          <div class="grid gap-4 p-4">
            {#if kind === 'php'}
              {#if !customer}<PhpRuntime bind:draft franken={system.data?.frankenphp ?? ''} {versions} error={(name) => form.field(name)} />{/if}
              {#if draft.php.runtime !== 'frankenphp'}<Select label={t('version')} bind:value={draft.php_version} options={versions.map((value) => ({ value, label: `PHP ${value}` }))} class="max-w-xs" required error={form.field('php_version')} />
                {#if allowed('installComponent')}<p class="-mt-2 text-xs"><a class="link" href="/system/components">{t('otherVersion')}</a></p>{/if}{/if}
            {/if}
            {#if kind === 'php' || kind === 'static'}
              <TextField label={t('docroot')} help={t('docrootHelp')} bind:value={draft.docroot} mono maxlength={500} autocomplete="off" autocapitalize="off" spellcheck={false} class="max-w-md" error={form.field('docroot')} />
            {/if}
            {#if kind === 'php'}
              <Checkbox label={t('front')} help={t('frontHelp')} bind:checked={draft.front_controller} />
              <div class="grid grid-cols-[repeat(auto-fit,minmax(min(100%,11rem),1fr))] gap-4">
                {@render amount(t('phpMemory'), 'php.memory_mb', () => draft.php.memory_mb, (value) => (draft.php.memory_mb = value))}
                {@render amount(t('upload'), 'php.upload_mb', () => draft.php.upload_mb, (value) => (draft.php.upload_mb = value))}
                {@render amount(t('time'), 'php.max_execution_s', () => draft.php.max_execution_s, (value) => (draft.php.max_execution_s = value))}
                {@render amount(t('children'), 'php.max_children', () => draft.php.max_children, (value) => (draft.php.max_children = value), t('childrenHelp'))}
              </div>
              <Checkbox label={t('errors')} help={t('errorsHelp')} bind:checked={draft.php.display_errors} />
            {/if}
            {#if kind === 'app'}
              <TextField label={t('command')} help={t('commandHelp')} bind:value={draft.command} readonly={customer} mono autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('command')} />
            {/if}
            {#if hasProcess(kind) && feature('mail') && !locked}<div><Checkbox label={t('mail')} help={t('mailUse')} bind:checked={() => draft.mail ?? false, (on) => (draft.mail = on)} />{#if form.field('mail')}<p class="mt-1 text-xs text-danger" role="alert">{form.field('mail')}</p>{/if}</div>{/if}
            {#if kind === 'app' || kind === 'proxy'}
              <div class="max-w-md">{@render amount(t('port'), 'port', () => draft.port, (value) => (draft.port = value), kind === 'app' ? t('portHelp') : t('proxyPort'), customer)}</div>
            {/if}
          </div>
        </Section>

        {#if kind === 'php'}<PhpMore bind:php={draft.php} error={(name) => form.field(name)} />{/if}
        {#if hasProcess(kind)}
          <Section folded reveal={invalid('limits.')} title={t('limits')} text={t('limitsText', { memory: bytes(draft.limits.memory_mb * 1024 ** 2), cpu: draft.limits.cpu_percent, tasks: draft.limits.tasks })}>
            {#if locked}<p class="help px-4 pt-4">{t('limitsLocked')}</p>{/if}
            {#if suggested && !isSuggested(draft, suggested)}
              <div class="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 pt-4"><p class="min-w-0 flex-1 basis-60 text-[13px] text-muted">{t(kind === 'php' ? 'suggestedPhp' : 'suggested', { memory: bytes(suggested.memory_mb * 1024 ** 2), cpu: suggested.cpu_percent, count: suggested.max_children })}</p><button type="button" class="btn btn-sm" onclick={fill}>{t('fill')}</button></div>
            {/if}
            <div data-limits class="grid grid-cols-[repeat(auto-fit,minmax(min(100%,11rem),1fr))] gap-4 p-4">
              {@render amount(t('memory'), 'limits.memory_mb', () => draft.limits.memory_mb, (value) => (draft.limits.memory_mb = value), t('memoryHelp'), locked)}
              {@render amount(t('cpu'), 'limits.cpu_percent', () => draft.limits.cpu_percent, (value) => (draft.limits.cpu_percent = value), t('cpuHelp'), locked)}
              {@render amount(t('tasks'), 'limits.tasks', () => draft.limits.tasks, (value) => (draft.limits.tasks = value), undefined, locked)}
            </div>
          </Section>
          {#if !customer}<Section folded reveal={invalid('redis_mb', 'memcached_mb')} title={t('caches')} text={caches ? t('cachesText', { names: caches }) : t('cachesOff')}>
            {#if locked}<p class="help px-4 pt-4">{t('limitsLocked')}</p>{/if}
            <div class="grid gap-4 p-4 md:grid-cols-2">
              {@render cache(t('redis'), t('redisHelp'), 'redis_mb')}
              {@render cache(t('memcached'), t('memcachedHelp'), 'memcached_mb')}
            </div>
          </Section>{/if}
        {/if}
        {#if kind !== 'proxy'}<Section folded reveal={invalid('workers')} title={t('workers')} text={workerNames ? t('workersOn', { names: workerNames }) : t('workersOff')}><WorkerList bind:workers={draft.workers} php={kind === 'php'} error={(name) => form.field(name)} /></Section>{/if}
      {:else if tab === 'speed'}
        <Speed {site} bind:draft error={(name) => form.field(name)} />
      {:else if tab === 'access'}
        <Section title={t('access')} text={t('accessText')}>
          <div class="grid gap-4 p-4">
            <div class="grid gap-4 md:grid-cols-2">
              <LinesField label={t('allow')} help={t('allowHelp')} bind:value={draft.allow_ips} error={form.field('allow_ips')} />
              <LinesField label={t('deny')} help={t('denyHelp')} bind:value={draft.deny_ips} error={form.field('deny_ips')} />
            </div>
            <div class="max-w-md">{@render amount(t('rate'), 'rate_limit_rps', () => draft.rate_limit_rps, (value) => (draft.rate_limit_rps = value), t('rateHelp'))}</div>
            {#if kind === 'php'}<div class="max-w-md">{@render amount(t('perVisitor'), 'php_per_visitor', () => draft.php_per_visitor ?? 0, (value) => (draft.php_per_visitor = value), t('perVisitorHelp'))}</div>{/if}
            <Checkbox label={t('hotlink')} bind:checked={draft.hotlink_protection} />
          </div>
        </Section>

        <Section title={t('signIn')} text={t('signInText')}>
          <div class="grid gap-4 p-4 md:grid-cols-2">
            {@render amount(t('loginLimit'), 'login_limit', () => draft.login_limit ?? 0, (value) => (draft.login_limit = value), t('loginLimitHelp'))}
            <LinesField label={t('loginPaths')} help={t('loginPathsHelp')} bind:value={draft.login_paths} error={form.field('login_paths')} />
          </div>
        </Section>

        <Section title={t('protect')}>
          <div class="grid gap-4 p-4">
            <Checkbox label={t('maintenance')} help={t('maintenanceHelp')} bind:checked={draft.maintenance} />
            {#if hasProcess(kind)}
              <Checkbox label={t('lock')} help={t('lockHelp')} bind:checked={draft.lock_code} />
              {#if draft.lock_code}<div class="ms-6 max-w-md"><LinesField label={t('writable')} help={t('writableHelp')} bind:value={draft.writable_paths} error={form.field('writable_paths')} /></div>{/if}
            {/if}
          </div>
        </Section>
        <Section title={t('protectedTitle')}>
          <div class="max-w-md p-4"><LinesField label={t('protected')} help={t('protectedHelp')} bind:value={draft.protected_paths} error={form.field('protected_paths')} /><p class="mt-2 text-[13px] text-muted">{t('protectedGap')}</p></div>
        </Section>
      {:else if tab === 'rules'}
        <Section title={t('snippet')} text={rules ? t('snippetSet', { count: rules }) : t('snippetText')}>
          <div class="p-4"><div class="mb-3 empty:hidden"><DraftBox kind="nginx" siteId={site.id} onvalue={(value) => (draft.snippet = draft.snippet.trim() ? `${draft.snippet.trimEnd()}\n\n${value}` : value)} /></div><CodeEditor label={t('snippetLabel')} bind:value={draft.snippet} language="nginx" class="h-48" />{#if form.field('snippet')}<p class="mt-1 flex items-start gap-1 text-xs text-danger" role="alert"><Icon name="circle-alert" class="mt-px size-3.5" />{form.field('snippet')}</p>{/if}<p class="help">{t('snippetHelp')}</p></div>
        </Section>
      {/if}

      {#if dirty || form.message || site.state === 'failed'}
        <div data-bar class="sticky bottom-0 z-10 -mb-3.5 grid gap-2 rounded-lg border border-border-strong bg-surface p-3 shadow-modal">
          {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
          {#if elsewhere}<Notice type="warning">{t('elsewhere')} <button type="button" class="link" onclick={() => { reset(); form.clear(); }}>{t('reload')}</button></Notice>{/if}
          <div class="flex flex-wrap items-center gap-2">
            <p class="me-auto flex items-center gap-1.5 text-[13px] font-medium" role="status"><Icon name={dirty ? 'pencil' : 'rotate-ccw'} class="text-muted" />{dirty ? t('unsaved') : t('again')}</p>
            {#if dirty}<button type="button" class="btn btn-ghost" onclick={() => { reset(); form.clear(); void backToField(); }}>{t('discard')}</button>{/if}
            {#if allowed('previewSite')}<button type="button" class="btn" onclick={preview}>{t('preview')}</button>{/if}
            <SubmitButton label={dirty ? t('save') : t('apply')} busy={form.busy} />
          </div>
        </div>
      {/if}
    </form>
    <div class="max-w-4xl">{#if tab === 'access'}<BasicAuth {site} />{:else if tab === 'history'}<HistoryList filter={{ site: id }} />{:else if tab === 'danger'}<DangerZone {site} />{/if}</div>
  {/snippet}
</SubTabs>
{#if previewing}<PreviewDialog {id} {config} onclose={() => (previewing = false)} onsave={saveFromPreview} onfail={previewFailed} />{/if}
