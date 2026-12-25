<script lang="ts">
  import SecurityReport from '#lib/features/security/SecurityReport.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';

  const t = messages('security', { title: 'Security', audit: 'Audit log' });
</script>

<PageHeader title={t('title')}>
  {#snippet actions()}{#if allowed('listAudit')}<a class="btn btn-sm" href="/audit">{t('audit')}</a>{/if}{/snippet}
</PageHeader>
<Page>{#if allowed('getSecurityReport')}<SecurityReport />{:else}<Forbidden />{/if}</Page>
