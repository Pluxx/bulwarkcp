<script lang="ts">
  import { limitReached } from '#lib/features/customer/limits.ts';
  import SiteWizard from '#lib/features/sites/SiteWizard.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';

  const t = messages('sites.new', { title: 'Create site', sites: 'Sites', forbidden: 'Only admins can create sites', full: 'You can’t create another site now' });
  /** Not followed: the new site counts at once, while the wizard still has work to do. */
  const reached = limitReached('sites');
</script>

<PageHeader title={t('title')} parents={[{ label: t('sites'), href: '/sites' }]} />
<Page>
  {#if !allowed('createSite')}<EmptyState icon="lock" title={t('forbidden')} />
  {:else if reached}<div class="card"><EmptyState icon="globe" title={t('full')} text={reached}><a class="btn" href="/sites">{t('sites')}</a></EmptyState></div>
  {:else}<SiteWizard />{/if}
</Page>
