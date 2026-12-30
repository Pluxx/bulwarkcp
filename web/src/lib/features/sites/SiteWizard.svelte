<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed, feature, isCustomer, session } from '#lib/session.svelte.ts';
  import { errorText, toast } from '#lib/toast.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import type { IconName } from '#lib/ui/icons.ts';
  import Notice from '#lib/ui/Notice.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { refusal, targetsOptions } from '../backups/backup.ts';
  import { limitReached } from '../customer/limits.ts';
  import InstallNotice from '../databases/InstallNotice.svelte';
  import { ENGINES } from '../databases/queries.ts';
  import { systemOptions } from '../system/queries.ts';
  import { newAppDraft, type NewApp } from '../apps/app.ts';
  import FeatureGate from '../settings/FeatureGate.svelte';
  import AdminFields from './AdminFields.svelte';
  import { APPS, appProblems, isApp, missingFor, phpFor } from './apps.ts';
  import DnsRecords from './DnsRecords.svelte';
  import { cleanDomain, hasAdmin, hasWww, isDomain, isPhp, isWildcard, newDraft, suggestName, toRequest, type Kind } from './draft.ts';
  import { sitesOptions } from './queries.ts';
  import { guardLeave } from './leave.ts';
  import { problemsOf, RANGES, toDraft } from './settings/form.ts';
  import { loginOf, started } from './started.svelte.ts';
  import { withTemplate } from './template.ts';
  import { newSetup } from './wordpress.ts';

  const t = messages('sites.wizard', {
    like: 'Settings like', usual: 'The usual ones', likeHelp: 'Takes over the PHP version and its settings, limits, caches, protection against too many requests and blocked addresses. Not the files, domains, passwords, allowed addresses, own nginx rules, cron jobs and variables.',
    apps: 'Install an app', own: 'Bring your own code', wordpress: 'WordPress', wordpressText: 'Blogs and small websites', typo3: 'TYPO3', typo3Text: 'Larger websites with several editors', drupal: 'Drupal', drupalText: 'Structured content and communities', symfony: 'Symfony', symfonyText: 'A new project for your own application', astro: 'Astro', astroText: 'A fast static site, built from code',
    php: 'Empty PHP site', phpText: 'Laravel or your own PHP code', static: 'Static files', staticText: 'HTML, or the build of a frontend', app: 'Node.js app', appText: 'Or Python, Go: anything that listens on a port', go: 'Go application', goText: 'In a container, from an image or a Git repository', proxy: 'Proxy', proxyText: 'Passes requests on to a port of this server',
    domain: 'Domain', domainHelp: 'Without https://. You can add more later.', yours: 'your domain', www: 'Send www.{domain} to {domain}', backup: 'Back up daily to {target}', target: 'Backup target',
    webapp: 'With the packages for a classic website', webappHelp: 'Twig, forms, Doctrine and more. Without them the project is as small as possible, good for an API.', command: 'Start command', commandHelp: 'Runs in the site’s folder without a shell, e.g. node server.js', node: 'Apps in other languages do without it.', port: 'Port', portHelp: 'The app listens here on 127.0.0.1.',
    more: 'More options', name: 'Site name', nameHelp: 'Names the folder and the system user: lowercase letters and digits. It cannot be changed later.', nameBad: 'Use 1 to 24 lowercase letters and digits, starting with a letter.', nameTaken: 'A site with this name exists already.', phpVersion: 'PHP version', docroot: 'Public folder', docrootHelp: 'Inside the site’s code. Only this folder is served.', front: 'Route requests to index.php',
    database: 'Database', none: 'No database', databaseHelp: 'Creates an empty database with its own user.', noAuto: 'New sites get no certificate by themselves; that is switched off in the settings. You can request one under Certificates.', certificate: 'Get a free certificate', certificateHelp: 'From Let’s Encrypt, renewed automatically.', wildcard: 'A wildcard needs a DNS account. Request its certificate under Certificates once the site exists.', noWildcard: 'Enter a domain without a wildcard. An admin can set one up.',
    memory: 'Memory (MB)', cpu: 'Processor (%)', cpuHelp: '100 is one full core.', tasks: 'Processes and threads', create: 'Create site', cancel: 'Cancel',
    uptime: 'Tell me when it is down', uptimeHelp: 'Opens the site every 5 minutes, starting now. Leave it off until the domain leads here and your code is in place.', noBackup: 'The site is being created, but its backup schedule could not be set up. Set it up in the site under Backups. {reason}', noUptime: 'The site is being created, but the check whether it is up could not be set up. {reason}', noNext: 'The site is being created, but the server did not answer afterwards. Look at its backups and uptime check, which may be missing.', leave: 'The site is not created yet, and what you entered would be lost.',
  });
  /** Customers get websites; programs, ports, limits and wildcards are for admins. */
  const customer = isCustomer();
  const PROGRAMS: [Kind, IconName][] = [['app', 'brand-nodejs'], ['go', 'brand-golang'], ['proxy', 'proxy']];
  const CHOICES: ['apps' | 'own', [Kind, IconName][]][] = [
    ['apps', [['wordpress', 'brand-wordpress'], ['typo3', 'template'], ['drupal', 'brand-drupal'], ['symfony', 'brand-symfony'], ['astro', 'brand-astro']]],
    ['own', [['php', 'brand-php'], ['static', 'brand-html5'], ...(customer ? [] : PROGRAMS)]],
  ];
  const LIMITS = [['memory_mb', 'memory'], ['cpu_percent', 'cpu'], ['tasks', 'tasks']] as const;
  const MORE = ['name', 'php_version', 'docroot', 'database', ...LIMITS.map(([field]) => `limits.${field}`)];
  const SETUP = (['title', 'admin_user', 'admin_email', 'admin_password'] as const).flatMap((field) => [`wordpress.${field}`, `setup.${field}`]);

  const system = createQuery(() => systemOptions());
  const sites = createQuery(() => sitesOptions());
  const trashed = createQuery(() => sitesOptions(true));
  const targets = createQuery(() => ({ ...targetsOptions(), enabled: allowed('listBackupTargets') }));

  /** Other pages link here with a kind and a port. */
  const wanted = page.url.searchParams;
  const kinds = CHOICES.flatMap(([, choices]) => choices.map(([kind]) => kind));
  const draft = $state({ ...newDraft(newSetup(session.user?.email)), kind: kinds.find((kind) => kind === wanted.get('kind')) ?? 'php', port: Number(wanted.get('port')) || 3000 });
  /** Undefined until somebody types a name. */
  let ownName = $state<string>();
  let container = $state<NewApp>({ app: newAppDraft(), domains: '', certificate: true, keyFirst: false });
  let backup = $state(true);
  let uptime = $state(false);
  let created = false;
  guardLeave(() => (!created && draft.kind !== 'go' && (draft.domain.trim() || draft.command.trim() || draft.setup.title.trim() || ownName) ? t('leave') : undefined));
  const usable = $derived(targets.data?.filter((one) => !refusal(one, 'snapshots', feature('cloud'))) ?? []);
  let pickedTarget = $state(0);
  const target = $derived((usable.find(({ id }) => id === pickedTarget) ?? usable[0])?.id ?? 0);

  const watchable = $derived(allowed('createUptime') && !isWildcard(cleanDomain(draft.domain)));
  const taken = $derived([...(sites.data ?? []), ...(trashed.data ?? [])].map((site) => site.name));
  const domain = $derived(cleanDomain(draft.domain));
  const names = $derived(isDomain(domain) ? [domain, ...(draft.www && hasWww(domain) ? [`www.${domain}`] : [])] : [t('yours')]);
  const name = $derived(ownName ?? suggestName(domain, taken));
  const phpVersions = $derived([...phpFor(draft.kind, system.data?.php_versions ?? [])].sort().reverse());
  const php = $derived(phpVersions.includes(draft.php) ? draft.php : (phpVersions[0] ?? ''));

  const database = $derived(hasAdmin(draft.kind) ? 'mariadb' : draft.database);
  const databasesOff = $derived(database !== 'none' && !feature('databases'));
  const noDatabase = $derived(limitReached('databases'));
  const missing = $derived(missingFor(draft.kind, system.data, draft.database).filter(({ id }) => !(databasesOff && id in ENGINES)));
  const setupKey = $derived(draft.kind === 'wordpress' ? 'wordpress' : 'setup');

  /** Another site whose settings the new one starts with. */
  let like = $state(0);
  const serves = $derived(isApp(draft.kind) ? APPS[draft.kind].kind : draft.kind);
  const models = $derived(customer || serves === 'proxy' ? [] : (sites.data ?? []).filter((site) => site.kind === serves && !site.container_app));
  const model = createQuery(() => ({ queryKey: keys.sites.one(like), queryFn: () => ok(api.GET('/sites/{site_id}', { params: { path: { site_id: like } } })), enabled: like > 0 }));
  const chosenModel = $derived(models.some(({ id }) => id === like));
  const template = $derived(chosenModel ? model.data?.config : undefined);
  $effect(() => {
    if (!template) return;
    draft.limits = { ...template.limits };
    if (template.php_version) draft.php = template.php_version;
    return () => { // another choice must not keep half of this one
      draft.limits = newDraft().limits;
      draft.php = '';
    };
  });

  const form = new Form(async () => {
    // Zeros: the server sets the limits of a customer's site.
    const body = toRequest({ ...draft, name, php, ...(customer && { limits: { memory_mb: 0, cpu_percent: 0, tasks: 0 } }) });
    body.config = withTemplate(body.config, template);
    // The settings of PHP are left to the server, so they are no problem here.
    const problems = Object.entries(problemsOf(toDraft(body.config))).filter(([field]) => !field.startsWith('php.') && !(customer && field.startsWith('limits.')));
    const setup = isApp(draft.kind) ? Object.entries(appProblems(draft.kind, draft.setup)) : [];
    if (!form.check({
      ...Object.fromEntries(problems), ...Object.fromEntries(setup.map(([field, problem]) => [`${setupKey}.${field}`, problem])),
      ...(customer && isWildcard(domain) && { domains: t('noWildcard') }),
      name: isDomain(domain) && ((!/^[a-z][a-z0-9]{0,23}$/.test(name) && t('nameBad')) || (taken.includes(name) && t('nameTaken'))),
    })) return;
    const jobId = await startJob(ok(api.POST('/sites', { body })));
    created = true;
    // The site exists from here on: nothing below may keep the person on this form.
    const id = await ok(api.GET('/jobs/{id}', { params: { path: { id: jobId } } })).then(({ job }) => job.site_id, () => undefined);
    if (!id) {
      toast(t('noNext'), { type: 'warning' });
      return void (await goto('/sites'));
    }
    started.set(id, { job: jobId, login: loginOf(draft.kind, draft.setup) });
    void checkDns(id, body.config.domains.concat(body.config.redirect_domains));
    if (backup && target) await planBackups(id).catch((error) => toast(t('noBackup', { reason: errorText(error) ?? '' }), { type: 'error' }));
    if (uptime && watchable) await watch(id).catch((error) => toast(t('noUptime', { reason: errorText(error) ?? '' }), { type: 'error' }));
    await goto(`/sites/${id}`);
  }, ['domains', 'redirect_domains', 'command', 'port', ...MORE, ...SETUP]);

  /** Runs on while the new site opens, which shows what is missing. */
  async function checkDns(id: number, domains: string[]) {
    const results = await Promise.all(domains.filter((one) => !isWildcard(one)).map((one) => ok(api.GET('/dns-check', { params: { query: { domain: one } } })).catch(() => undefined)));
    started.set(id, { ...started.get(id)!, away: results.filter((result) => result !== undefined).filter((result) => !result.points_here) });
  }
  /** Over plain HTTP, because the certificate comes later; the site then leads on to HTTPS by itself. */
  async function watch(id: number) {
    await ok(api.POST('/uptime', { body: { url: `http://${domain}/`, keyword: '', interval_s: 300, enabled: true, site_id: id } }));
    await queryClient.invalidateQueries({ queryKey: keys.uptime });
  }
  /** With the time and the numbers that the server suggests. */
  async function planBackups(id: number) {
    const params = { path: { site_id: id } };
    const { hour, keep_daily, keep_weekly, keep_monthly } = await ok(api.GET('/sites/{site_id}/backup-plan', { params }));
    await ok(api.PUT('/sites/{site_id}/backup-plan', { params, body: { hour, keep_daily, keep_weekly, keep_monthly, target_id: target, enabled: true } }));
    await Promise.all([queryClient.invalidateQueries({ queryKey: keys.sites.one(id) }), queryClient.invalidateQueries({ queryKey: keys.backupPlans })]);
  }
</script>

{#snippet databaseGate()}<FeatureGate name="databases" icon="database" inline />{/snippet}

<div class="grid max-w-3xl gap-4">
  {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
  <div class="card grid gap-4 p-4">
    {#each CHOICES as [group, choices] (group)}
      <fieldset>
        <legend class="label">{t(group)}</legend>
        <div class="grid grid-cols-2 gap-2 lg:grid-cols-3">
          {#each choices as [kind, icon] (kind)}
            <label class="choice">
              <input type="radio" class="checkbox mt-0.5" name="kind" form="new-site" value={kind} bind:group={draft.kind} aria-labelledby="name-{kind}" aria-describedby="kind-{kind}" />
              <span class="min-w-0 flex-1"><span id="name-{kind}" class="block text-[13px] font-medium">{t(kind)}</span><span id="kind-{kind}" class="help mt-0 block max-sm:hidden">{t(`${kind}Text`)}</span></span>
              <Icon name={icon} class="size-6 text-muted max-sm:hidden" />
            </label>
          {/each}
        </div>
      </fieldset>
    {/each}
    {#if hasAdmin(draft.kind) && databasesOff}{@render databaseGate()}{/if}
    {#if hasAdmin(draft.kind) && !databasesOff && noDatabase}<Notice type="warning">{noDatabase}</Notice>{/if}
    {#if draft.kind === 'go'}<FeatureGate name="docker" icon="docker" inline />{/if}
    {#each missing as { id, name: title, cost } (id)}<InstallNotice component={id} name={title} text={cost} />{/each}
    {#if draft.kind === 'app' && system.data?.node_versions.length === 0}<InstallNotice component="node24" name="Node.js 24" text={t('node')} />{/if}
    {#if system.isError}<ErrorState error={system.error} retry={() => system.refetch()} />{/if}
  </div>

{#if draft.kind === 'go'}
  {#await import('../apps/CreateApp.svelte')}<Skeleton class="h-96" />{:then { default: CreateApp }}<CreateApp bind:draft={container} {taken} />{/await}
{:else}
<form id="new-site" class="grid gap-4" novalidate onsubmit={form.submit}>
  <div class="card grid gap-4 p-4">
    <TextField label={t('domain')} help={t('domainHelp')} bind:value={draft.domain} name="domain" inputmode="url" autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('domains') ?? form.field('redirect_domains')} />
    {#if isDomain(domain) && hasWww(domain)}<Checkbox label={t('www', { domain })} bind:checked={draft.www} />{/if}
    <DnsRecords {names} />
    {#if hasAdmin(draft.kind)}<AdminFields bind:setup={draft.setup} app={t(draft.kind)} error={(field) => form.field(`${setupKey}.${field}`)} />{/if}
    {#if draft.kind === 'symfony'}<Checkbox label={t('webapp')} help={t('webappHelp')} bind:checked={draft.webapp} />{/if}
    {#if draft.kind === 'app'}<TextField label={t('command')} help={t('commandHelp')} bind:value={draft.command} mono autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('command')} />{/if}
    {#if draft.kind === 'app' || draft.kind === 'proxy'}<TextField label={t('port')} help={draft.kind === 'app' ? t('portHelp') : undefined} type="number" min={RANGES.port[0]} max={RANGES.port[1]} bind:value={draft.port} mono class="max-w-40" required error={form.field('port')} />{/if}
    {#if target}<Checkbox label={t('backup', { target: targets.data?.find(({ id }) => id === target)?.name ?? '' })} bind:checked={backup} />{/if}
    {#if watchable}<Checkbox label={t('uptime')} help={t('uptimeHelp')} bind:checked={uptime} />{/if}
  </div>

  <Section folded title={t('more')} text={[name && `${t('name')}: ${name}`, isPhp(draft.kind) && php && `PHP ${php}`].filter(Boolean).join(', ')} reveal={MORE.some((field) => form.field(field))}>
    <div class="grid gap-4 p-4">
      <TextField label={t('name')} help={t('nameHelp')} bind:value={() => name, (value) => (ownName = value)} name="site-name" mono maxlength={24} class="max-w-md" autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('name')} />
      {#if models.length}<Select label={t('like')} help={t('likeHelp')} bind:value={like} options={[{ value: 0, label: t('usual') }, ...models.map(({ id, domain: label }) => ({ value: id, label }))]} class="max-w-md" error={chosenModel && model.isError ? errorText(model.error) : undefined} />{/if}
      {#if isPhp(draft.kind)}<Select label={t('phpVersion')} bind:value={() => php, (value) => (draft.php = value)} options={phpVersions.map((value) => ({ value, label: `PHP ${value}` }))} class="max-w-xs" required error={form.field('php_version')} />{/if}
      {#if draft.kind === 'php' || draft.kind === 'static'}<TextField label={t('docroot')} help={t('docrootHelp')} bind:value={draft.docroot} mono autocomplete="off" autocapitalize="off" spellcheck={false} class="max-w-md" error={form.field('docroot')} />{/if}
      {#if draft.kind === 'php'}<Checkbox label={t('front')} bind:checked={draft.frontController} />{/if}
      {#if !hasAdmin(draft.kind)}
        {#if feature('databases') && noDatabase}<p class="text-[13px] text-muted">{noDatabase}</p>{:else if feature('databases')}<Select label={t('database')} help={t('databaseHelp')} bind:value={draft.database} class="max-w-xs" options={[{ value: 'none', label: t('none') }, ...Object.entries(ENGINES).map(([value, label]) => ({ value: value as keyof typeof ENGINES, label }))]} error={form.field('database')} />{:else}{@render databaseGate()}{/if}
      {/if}
      {#if isWildcard(domain) && !customer}<p class="text-[13px] text-muted">{t('wildcard')}</p>{:else if session.info?.auto_certificates === false}<p class="text-[13px] text-muted">{t('noAuto')}</p>{:else}<Checkbox label={t('certificate')} help={t('certificateHelp')} bind:checked={draft.certificate} />{/if}
      {#if backup && usable.length > 1}<Select label={t('target')} bind:value={() => target, (id) => (pickedTarget = id)} options={usable.map(({ id, name: label }) => ({ value: id, label }))} class="max-w-xs" />{/if}
      {#if draft.kind !== 'proxy' && !customer}
        <div class="grid items-start gap-3 sm:grid-cols-3">
          {#each LIMITS as [field, label] (field)}<TextField label={t(label)} help={field === 'cpu_percent' ? t('cpuHelp') : undefined} type="number" min={RANGES[`limits.${field}`][0]} max={RANGES[`limits.${field}`][1]} bind:value={draft.limits[field]} error={form.field(`limits.${field}`)} />{/each}
        </div>
      {/if}
    </div>
  </Section>

  <div class="flex justify-end gap-2">
    <a class="btn btn-ghost" href="/sites">{t('cancel')}</a>
    <SubmitButton label={t('create')} busy={form.busy} disabled={databasesOff || (chosenModel && !template) || missing.length > 0 || Boolean(database !== 'none' && noDatabase)} />
  </div>
</form>
{/if}
</div>
