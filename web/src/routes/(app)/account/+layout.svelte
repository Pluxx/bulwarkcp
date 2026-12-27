<script lang="ts">
  import { maskEmails } from '#lib/mask.ts';
  import { page } from '$app/state';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed, session } from '#lib/session.svelte.ts';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import Tabs from '#lib/ui/Tabs.svelte';
  import type { LayoutProps } from './$types';

  const t = messages('account', { title: 'Account', security: 'Sign-in', sessions: 'Sessions', tokens: 'API tokens' });
  let { children }: LayoutProps = $props();
</script>

<PageHeader title={t('title')}>
  {#snippet extra()}<span class="truncate text-[13px] text-muted">{maskEmails(session.user?.email ?? '')}</span>{/snippet}
  {#snippet tabs()}
    <Tabs
      label={t('title')}
      current={page.url.pathname}
      items={[
        { id: '/account', href: '/account', label: t('security'), icon: 'key' as const },
        { id: '/account/sessions', href: '/account/sessions', label: t('sessions'), icon: 'monitor' as const },
        ...(allowed('listTokens') ? [{ id: '/account/tokens', href: '/account/tokens', label: t('tokens'), icon: 'terminal' as const }] : []),
      ]}
    />
  {/snippet}
</PageHeader>
<Page>{@render children()}</Page>
