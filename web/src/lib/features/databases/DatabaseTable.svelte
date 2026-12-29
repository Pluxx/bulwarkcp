<script lang="ts">
  import type { Snippet } from 'svelte';
  import { bytes, date } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Menu, { type MenuItem } from '#lib/ui/Menu.svelte';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import type { Database } from './queries.ts';
  import { tip } from '#lib/ui/tip.ts';

  const t = messages('databases.table', {
    name: 'Name', site: 'Site', noSite: 'No site', size: 'Size', state: 'State', ready: 'Ready', created: 'Created', actions: 'Actions', more: 'More actions for {name}', open: 'Open in LDB', openOf: 'Open in LDB: {name}',
    password: 'Access data', reset: 'New password', dump: 'Write a dump', import: 'Import or download a dump', drop: 'Drop database', filter: 'Filter databases',
  });
  export type DatabaseAction = 'password' | 'reset' | 'dump' | 'import' | 'drop' | 'open';
  type Props = { label: string; databases: Database[]; siteName: (id: number) => string | undefined; onaction: (action: DatabaseAction, database: Database) => void; empty: Snippet };
  let { label, databases, siteName, onaction, empty }: Props = $props();

  const site = (db: Database) => (db.site_id ? (siteName(db.site_id) ?? `#${db.site_id}`) : t('noSite'));
  function menu(db: Database): MenuItem[] {
    const ready = db.state === 'active';
    const run = (action: DatabaseAction) => () => onaction(action, db);
    return [
      { label: t('password'), icon: 'eye', run: run('password') },
      ...(ready ? [{ label: t('reset'), icon: 'key' as const, run: run('reset') }] : []),
      // Dumps live in the folder of the site.
      ...(ready && db.site_id ? [{ label: t('dump'), icon: 'download' as const, run: run('dump'), separated: true }, { label: t('import'), icon: 'upload' as const, run: run('import') }] : []),
      { label: t('drop'), icon: 'trash', danger: true, separated: true, run: run('drop') },
    ];
  }
  const columns = $derived<Column<Database>[]>([
    { key: 'name', label: t('name'), value: (db) => db.name, cell: name },
    { key: 'site', label: t('site'), value: site, cell: siteLink, from: 'sm' },
    { key: 'size', label: t('size'), value: (db) => db.size, cell: size, num: true },
    { key: 'state', label: t('state'), value: (db) => db.state, cell: state, from: 'sm' },
    { key: 'created', label: t('created'), value: (db) => db.created_at, cell: created, from: 'lg' },
    ...(allowed('openLdb') ? [{ key: 'actions', label: t('actions'), quiet: true, num: true, cell: actions }] : []),
  ]);
</script>

{#snippet name(db: Database)}<span class="font-mono text-xs font-medium break-all">{db.name}</span>{/snippet}
{#snippet siteLink(db: Database)}{#if db.site_id}<a class="link break-all" href="/sites/{db.site_id}">{site(db)}</a>{:else}<span class="text-muted">{t('noSite')}</span>{/if}{/snippet}
{#snippet size(db: Database)}{bytes(db.size)}{/snippet}
{#snippet state(db: Database)}<State state={db.state} label={db.state === 'active' ? t('ready') : undefined} />{/snippet}
{#snippet created(db: Database)}{date(db.created_at)}{/snippet}
{#snippet actions(db: Database)}
  <div class="flex justify-end gap-1">
    {#if db.state === 'active'}
      <button type="button" class="btn btn-sm" aria-label={t('openOf', { name: db.name })} {...tip(t('open'))} onclick={() => onaction('open', db)}><Icon name="external-link" /><span class="max-md:hidden">{t('open')}</span></button>
    {/if}
    <Menu label={t('more', { name: db.name })} items={menu(db)} />
  </div>
{/snippet}

<Table {label} rows={databases} {columns} key={(db) => db.id} filter={databases.length > 8 ? t('filter') : undefined} sort={{ key: 'name', down: false }} {empty} />
