<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { goto } from '$app/navigation';
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { feature, session } from '#lib/session.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import InstallNotice from '../databases/InstallNotice.svelte';
  import { systemOptions } from '../databases/queries.ts';
  import AdminFields from './AdminFields.svelte';
  import { APP_IDS, appProblems, APPS, appSetup, missingFor, phpFor, type AppId } from './apps.ts';
  import type { Site } from './site.ts';
  import { loginOf, started } from './started.svelte.ts';
  import { newSetup, type AdminSetup } from './wordpress.ts';

  const t = messages('sites.appDialog', {
    title: 'Install an app', text: 'The folder of the site has to be empty. The app sets the public folder and locks its code; you can change that later in the settings.', database: '{app} uses the MariaDB database of the site, or gets a new one.',
    app: 'App', webapp: 'With the packages for a classic website', install: 'Install {app}', cancel: 'Cancel', php: '{app} does not run with PHP {version}. Choose another version in the settings of the site first.', off: '{app} needs a database, but databases are switched off under Settings, Features.',
  });
  let { site, onclose }: { site: Site; onclose: () => void } = $props();
  const system = createQuery(() => systemOptions());
  const choices = $derived(APP_IDS.filter((id) => APPS[id].kind === site.config.kind));
  // The one whose public folder the site has already: a retry after a failed installation.
  const guess = () => choices.find((id) => APPS[id].docroot === site.config.docroot) ?? choices[0]!;
  let app = $state<AppId>(guess());
  let setup = $state(newSetup(session.user?.email));
  let webapp = $state(true);
  const { name, kind, admin } = $derived(APPS[app]);
  const missing = $derived(missingFor(app, system.data));
  const blocked = $derived((kind === 'php' && !phpFor(app, [site.config.php_version]).length && t('php', { app: name, version: site.config.php_version })) || (admin && !feature('databases') && t('off', { app: name })));

  const FIELDS = ['title', 'admin_user', 'admin_email', 'admin_password'] as const;
  const form = new Form(async () => {
    const problems = appProblems(app, setup);
    if (!form.check(Object.fromEntries(Object.entries(problems).map(([field, problem]) => [`setup.${field}`, problem])))) return;
    const job = await startJob(ok(api.POST('/sites/{site_id}/app', { params: { path: { site_id: site.id } }, body: { app, setup: appSetup(app, setup, webapp) } })));
    started.set(site.id, { job, login: loginOf(app, setup) });
    onclose();
    await goto(`/sites/${site.id}`);
  }, FIELDS.map((field) => `setup.${field}`));
</script>

<Dialog title={t('title')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <p class="text-[13px] text-muted">{t('text')}{#if admin}{' '}{t('database', { app: name })}{/if}</p>
    {#if choices.length > 1}<Select label={t('app')} bind:value={app} options={choices.map((value) => ({ value, label: APPS[value].name }))} class="max-w-xs" />{/if}
    {#each missing as component (component.id)}<InstallNotice component={component.id} name={component.name} text={component.cost} />{/each}
    {#if blocked}<Notice type="error">{blocked}</Notice>{/if}
    {#if admin}<AdminFields bind:setup app={name} error={(field: keyof AdminSetup) => form.field(`setup.${field}`)} />{/if}
    {#if app === 'symfony'}<Checkbox label={t('webapp')} bind:checked={webapp} />{/if}
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('install', { app: name })} busy={form.busy} disabled={!!blocked || missing.length > 0} />
  {/snippet}
</Dialog>
