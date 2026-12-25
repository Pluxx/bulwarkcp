<script lang="ts">
  import Firewall from '#lib/features/firewall/Firewall.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';

  const t = messages('firewall', { title: 'Firewall' });
</script>

<PageHeader title={t('title')} />
<Page>{#if allowed('getFirewall')}<Firewall />{:else}<Forbidden />{/if}</Page>
