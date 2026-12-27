<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import { stateOf, type App } from './app.ts';

  const t = messages('apps.table', { label: 'Apps with a domain', filter: 'Filter apps', name: 'Name', domain: 'Domain', source: 'Source', image: 'Image', git: 'Git', version: 'Version', noVersion: 'None yet', state: 'State' });
  /** All apps in containers, for admins. */
  let { apps }: { apps: App[] } = $props();
  const columns: Column<App>[] = [
    { key: 'name', label: t('name'), value: (app) => app.name, cell: name },
    { key: 'domain', label: t('domain'), value: (app) => app.domain, from: 'sm' },
    { key: 'state', label: t('state'), value: (app) => app.state, cell: state },
    { key: 'version', label: t('version'), value: (app) => app.version, cell: version, from: 'md' },
    { key: 'source', label: t('source'), value: (app) => t(app.source), from: 'lg' },
  ];
</script>

{#snippet name(app: App)}<a class="link font-medium" href="/sites/{app.site_id}/app">{app.name}</a>{/snippet}
{#snippet state(app: App)}<State {...stateOf(app.state)} />{#if app.last_error}<span class="mt-0.5 line-clamp-2 block text-xs break-words text-muted">{app.last_error}</span>{/if}{/snippet}
{#snippet version(app: App)}{#if app.version}<span class="font-mono text-xs break-all">{app.version}</span>{:else}{t('noVersion')}{/if}{/snippet}

<Table label={t('label')} rows={apps} {columns} key={(app) => app.site_id} filter={apps.length > 8 ? t('filter') : undefined} sort={{ key: 'name', down: false }} />
