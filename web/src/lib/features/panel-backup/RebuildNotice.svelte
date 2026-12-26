<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Notice from '#lib/ui/Notice.svelte';
  import { rebuildOptions, rebuildState } from './queries.ts';

  const t = messages('panelBackup.back', { open: 'The panel is back from a backup. One entry is not set up on this server yet.|The panel is back from a backup. {count} entries are not set up on this server yet.', done: 'The panel is back from a backup, and everything is set up.', show: 'Show the list' });
  const query = createQuery(() => ({ ...rebuildOptions(), enabled: allowed('getPanelRebuild') }));
</script>

{#if query.data?.length}
  {const { settled } = $derived(rebuildState(query.data))}
  {const left = $derived(query.data.length - settled)}
  <Notice type={left ? 'warning' : 'success'}>{left ? t('open', { count: left }) : t('done')} <a class="link" href="/backups/panel">{t('show')}</a></Notice>
{/if}
