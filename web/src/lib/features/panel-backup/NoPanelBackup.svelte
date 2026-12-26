<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Notice from '#lib/ui/Notice.svelte';
  import { panelBackupOptions } from './queries.ts';

  const t = messages('panelBackup.missing', { text: 'The panel itself is not backed up. If this server is lost, all settings, users and stored passwords are lost with it.', set: 'Set up the backup' });
  const query = createQuery(() => ({ ...panelBackupOptions(), enabled: allowed('getPanelBackup') }));
</script>

{#if query.data && !query.data.plan?.enabled}<Notice type="warning">{t('text')} <a class="link" href="/backups/panel">{t('set')}</a></Notice>{/if}
