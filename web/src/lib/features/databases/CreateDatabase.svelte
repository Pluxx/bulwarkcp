<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ApiError, ok } from '#lib/api/client.ts';
  import { sitesOptions } from '#lib/features/sites/queries.ts';
  import { systemOptions } from '#lib/features/system/queries.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import InstallNotice from './InstallNotice.svelte';
  import { ENGINES, isInstalled, type Engine } from './queries.ts';

  const t = messages('databases.create', {
    title: 'Create database', engine: 'Database server', site: 'Site', siteHelp: 'Its dumps and backups are stored with this site.', choose: 'Choose a site', noSite: 'Choose the site that uses the database.',
    name: 'Name', nameHelp: 'Also the name of its own user. The password is generated.', nameBad: 'Use 1 to 32 lowercase letters, digits and underscores, starting with a letter.',
    needSite: 'A database belongs to a site, and there is none yet.', createSite: 'Create a site first', cancel: 'Cancel',
  });
  let { engine: first = 'mariadb', oncreated, onclose }: { engine?: Engine; oncreated: (engine: Engine) => void; onclose: () => void } = $props();
  const system = createQuery(() => systemOptions());
  const sites = createQuery(() => sitesOptions());
  // svelte-ignore state_referenced_locally
  let engine = $state<Engine>(first);
  let siteId = $state(0);
  let name = $state('');
  let edited = $state(false);
  /** The server refused this engine as missing, whatever the cached list says. */
  let refused = $state<Engine>();
  const missing = $derived(refused === engine || !isInstalled(system.data, engine));

  const form = new Form(async () => {
    if (!form.check({ site_id: !siteId && t('noSite'), name: !/^[a-z][a-z0-9_]{0,31}$/.test(name) && t('nameBad') })) return;
    try {
      await startJob(ok(api.POST('/databases', { body: { engine, name, site_id: siteId } })));
    } catch (error) {
      if (!(error instanceof ApiError && error.code === 'engine_missing')) throw error;
      refused = engine;
      return;
    }
    oncreated(engine);
    onclose();
  }, ['engine', 'name', 'site_id']);

  function suggest(id: number) {
    if (!edited) name = sites.data?.find((site) => site.id === id)?.name ?? '';
  }
</script>

<Dialog title={t('title')} size="sm" {onclose} onsubmit={form.submit} busy={form.busy}>
  <Load query={sites} rows={3}>
    {#snippet children(list)}
      {#if list.length === 0}
        <p class="text-[13px]">{t('needSite')} {#if allowed('createSite')}<a class="link" href="/sites/new">{t('createSite')}</a>{/if}</p>
      {:else}
        <div class="grid gap-4">
          {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
          <Select label={t('site')} help={t('siteHelp')} bind:value={siteId} onchange={(event) => suggest(Number(event.currentTarget.value) || siteId)} options={[{ value: 0, label: t('choose'), disabled: true }, ...list.map((site) => ({ value: site.id, label: site.domain }))]} required error={form.field('site_id')} />
          <Select label={t('engine')} bind:value={engine} options={Object.entries(ENGINES).map(([value, label]) => ({ value: value as Engine, label }))} error={form.field('engine')} />
          {#if missing}<InstallNotice component={engine} name={ENGINES[engine]} oninstalled={() => (refused = undefined)} />{/if}
          <TextField label={t('name')} help={t('nameHelp')} bind:value={name} oninput={() => (edited = true)} mono maxlength={32} autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('name')} />
        </div>
      {/if}
    {/snippet}
  </Load>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('title')} busy={form.busy} disabled={missing || !sites.data?.length} />
  {/snippet}
</Dialog>
