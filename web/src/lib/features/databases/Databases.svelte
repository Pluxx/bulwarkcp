<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ApiError, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { limitReached } from '#lib/features/customer/limits.ts';
  import { sitesOptions } from '#lib/features/sites/queries.ts';
  import { systemOptions } from '#lib/features/system/queries.ts';
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import CopyButton from '#lib/ui/CopyButton.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import SubTabs from '#lib/ui/SubTabs.svelte';
  import DatabaseTable, { type DatabaseAction } from './DatabaseTable.svelte';
  import ImportDump from './ImportDump.svelte';
  import InstallNotice from './InstallNotice.svelte';
  import SlowQueries from './SlowQueries.svelte';
  import { openInLdb } from './ldb.ts';
  import { databasesOptions, DB_HOST, DB_PORT, ENGINES, isInstalled, type Database, type Engine } from './queries.ts';

  const t = messages('databases.list', {
    tabs: 'Types of databases', summary: 'one database, {size}|{count} databases, {size}', table: '{engine} databases', none: 'No {engine} databases', noneText: 'A database belongs to a site and gets its own user and password.', create: 'Create database', optional: 'Install it only if a site needs it: it uses memory all the time.',
    access: 'Access data of {name}', host: 'Host', port: 'Port', local: 'Works only on this server. From elsewhere, use an SSH tunnel.', dbName: 'Database', user: 'User', password: 'Password', copy: 'Copy {what}', close: 'Close', cancel: 'Cancel',
    resetTitle: 'New password for {name}?', resetBody: 'The old password stops working at once. A site that got this database from the wizard is updated by itself; change it yourself everywhere else.', resetAction: 'Set new password',
    dropTitle: 'Drop the database {name}?', dropBody: 'All its data and its user are deleted. A last dump is written to the backups folder of the site.', dropBodyNoSite: 'All its data and its user are deleted. It belongs to no site, so there is no last dump.', dropAction: 'Drop database', memory: 'Memory', memoryOf: 'Memory of {engine}',
    ldbTitle: 'LDB is missing', ldbText: 'LDB is the web tool for looking into databases. It runs only while someone uses it.',
    tabTitle: 'Open {name} in LDB', tabText: 'The browser blocked the new tab. Use the button to open it. If nothing happens, allow pop-ups for this page.', tabAction: 'Open LDB',
  });
  type Props = { /** Type whose tab is open. */ engine?: Engine; oncreate: () => void };
  let { engine = $bindable(), oncreate }: Props = $props();
  const TYPES = Object.keys(ENGINES) as Engine[];
  const query = createQuery(() => databasesOptions());
  const system = createQuery(() => systemOptions());
  const sites = createQuery(() => sitesOptions());
  type Open = { kind: 'password'; database: Database; password: string } | { kind: 'import'; database: Database; siteId: number } | { kind: 'ldb' } | { kind: 'memory'; engine: Engine } | { kind: 'tab'; database: Database };
  let open = $state.raw<Open>();
  const close = () => (open = undefined);
  const siteName = (id: number) => sites.data?.find((site) => site.id === id)?.domain;

  const actions: Record<DatabaseAction, (database: Database) => Promise<unknown>> = {
    async open(database) {
      try {
        await openInLdb(database.id);
        close();
      } catch (error) {
        const code = error instanceof ApiError ? error.code : '';
        if (code === 'ldb_missing') open = { kind: 'ldb' };
        else if (code === 'popup_blocked') open = { kind: 'tab', database }; // the click was too long ago; a new one is allowed to
        else throw error;
      }
    },
    async password(database) {
      const { password } = await ok(api.POST('/databases/{id}/password', { params: { path: { id: database.id } } }));
      open = { kind: 'password', database, password };
    },
    async reset({ id, name }) {
      if (await confirmAction({ title: t('resetTitle', { name }), body: t('resetBody'), action: t('resetAction') })) await startJob(ok(api.PUT('/databases/{id}/password', { params: { path: { id } } })));
    },
    dump: ({ id }) => startJob(ok(api.POST('/databases/{id}/dump', { params: { path: { id } } })), { log: true }),
    async import(database) {
      if (database.site_id) open = { kind: 'import', database, siteId: database.site_id };
    },
    async drop({ id, name, site_id }) {
      if (await confirmAction({ title: t('dropTitle', { name }), body: t(site_id ? 'dropBody' : 'dropBodyNoSite'), action: t('dropAction'), danger: true, typed: name })) await startJob(ok(api.DELETE('/databases/{id}', { params: { path: { id } } })));
    },
  };
  const onaction = (action: DatabaseAction, database: Database) => void attempt(() => actions[action](database));
  const total = (list: Database[]) => list.reduce((sum, { size }) => sum + size, 0);
</script>

{#if system.isPending}<Skeleton />{:else}
  <Load {query}>
    {#snippet children(databases)}
      {const isMissing = (engine: Engine) => !isInstalled(system.data, engine) && !databases.some((database) => database.engine === engine)}
      <SubTabs label={t('tabs')} items={TYPES.map((id) => ({ id, label: ENGINES[id] }))} bind:current={() => engine ?? TYPES.find((id) => !isMissing(id)), (id) => (engine = id)}>
        {#snippet children(engine)}
          {const name = $derived(ENGINES[engine])}
          {const own = $derived(databases.filter((database) => database.engine === engine))}
          {#key engine}
            {#if isMissing(engine)}
              <InstallNotice component={engine} {name} text={t('optional')} />
            {:else}
              <div>
                {#if own.length || allowed('setDatabaseMemory')}
                  <div class="mb-2 flex flex-wrap items-center gap-x-3 gap-y-1">
                    {#if own.length}<p class="text-xs text-muted">{t('summary', { count: own.length, size: bytes(total(own)) })}</p>{/if}
                    {#if allowed('setDatabaseMemory')}<button type="button" class="btn btn-sm ms-auto" aria-label={t('memoryOf', { engine: name })} aria-haspopup="dialog" onclick={() => (open = { kind: 'memory', engine })}><Icon name="sliders" />{t('memory')}</button>{/if}
                  </div>
                {/if}
                <DatabaseTable label={t('table', { engine: name })} databases={own} {siteName} {onaction}>
                  {#snippet empty()}
                    <EmptyState icon="database" title={t('none', { engine: name })} text={t('noneText')}>
                      {#if allowed('createDatabase') && !limitReached('databases')}<button type="button" class="btn btn-sm" onclick={oncreate}>{t('create')}</button>{/if}
                    </EmptyState>
                  {/snippet}
                </DatabaseTable>
              </div>
              {#if allowed('getSlowQueries')}<SlowQueries {engine} />{/if}
            {/if}
          {/key}
        {/snippet}
      </SubTabs>
    {/snippet}
  </Load>
{/if}

{#if open?.kind === 'password'}
  {const { database, password } = $derived(open)}
  <Dialog title={t('access', { name: database.name })} size="sm" onclose={close}>
    <dl class="grid gap-3 text-[13px]">
      {#each [[t('host'), DB_HOST], [t('port'), DB_PORT[database.engine]], [t('dbName'), database.name], [t('user'), database.username], [t('password'), password]] as [what, value] (what)}
        <div><dt class="text-xs text-muted">{what}</dt><dd class="flex items-center gap-2"><span class="min-w-0 flex-1 font-mono break-all select-all">{value}</span><CopyButton value={value!} label={t('copy', { what: what! })} /></dd></div>
      {/each}
    </dl>
    <p class="help mt-3">{t('local')}</p>
    {#snippet footer()}<button type="button" class="btn" onclick={close}>{t('close')}</button>{/snippet}
  </Dialog>
{:else if open?.kind === 'import'}
  <ImportDump database={open.database} siteId={open.siteId} onclose={close} />
{:else if open?.kind === 'memory'}
  {#await import('./DatabaseMemory.svelte') then { default: DatabaseMemory }}<DatabaseMemory engine={open.engine} onclose={close} />{/await}
{:else if open?.kind === 'tab'}
  {const { database } = $derived(open)}
  <Dialog title={t('tabTitle', { name: database.name })} size="sm" onclose={close}>
    <p class="text-[13px]">{t('tabText')}</p>
    {#snippet footer()}
      <button type="button" class="btn" onclick={close}>{t('cancel')}</button>
      <button type="button" class="btn btn-primary" data-autofocus onclick={() => onaction('open', database)}>{t('tabAction')}</button>
    {/snippet}
  </Dialog>
{:else if open?.kind === 'ldb'}
  <Dialog title={t('ldbTitle')} size="sm" onclose={close}>
    <InstallNotice component="ldb" name="LDB" text={t('ldbText')} oninstalled={close} />
    {#snippet footer()}<button type="button" class="btn" onclick={close}>{t('close')}</button>{/snippet}
  </Dialog>
{/if}
