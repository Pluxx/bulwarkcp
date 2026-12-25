<script lang="ts">
  import AuditLog from '#lib/features/audit/AuditLog.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';

  const t = messages('audit.page', { title: 'Audit log' });
</script>

<PageHeader title={t('title')} />
<Page>{#if allowed('listAudit')}<AuditLog />{:else}<Forbidden />{/if}</Page>
