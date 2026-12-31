<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import Tabs from '#lib/ui/Tabs.svelte';

  const t = messages('coding.tabs', { label: 'Parts of this page', studio: 'Studio', workspaces: 'Workspaces' });
  let { current }: { current: 'studio' | 'workspaces' } = $props();
</script>

<Tabs label={t('label')} {current} items={[
  { id: 'studio', href: '/coding/studio', label: t('studio'), icon: 'list-checks' },
  { id: 'workspaces', href: '/coding', label: t('workspaces'), icon: 'terminal-ai' },
]} />
