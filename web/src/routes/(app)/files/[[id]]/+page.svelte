<script lang="ts">
  import CentralPage from '#lib/features/sites/central/CentralPage.svelte';
  import FileBrowser from '#lib/features/sites/files/FileBrowser.svelte';
  import { siteFiles } from '#lib/features/sites/files/source.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';

  const t = messages('files', { title: 'Files' });
</script>

{#if allowed('listFiles')}
  <CentralPage title={t('title')} section="files">{#snippet children(id)}<FileBrowser source={siteFiles(id)} />{/snippet}</CentralPage>
{:else}<PageHeader title={t('title')} /><Page><Forbidden /></Page>{/if}
