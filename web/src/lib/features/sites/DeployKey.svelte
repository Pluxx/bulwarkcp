<script lang="ts">
  import type { Snippet } from 'svelte';
  import { messages } from '#lib/i18n/index.ts';
  import CopyButton from '#lib/ui/CopyButton.svelte';
  import Section from '#lib/ui/Section.svelte';

  const t = messages('sites.deployKey', {
    key: 'Deploy key', keyText: 'For private repositories: add this key at your Git host as a deploy key. Reading is enough.', keyWhere: 'GitHub: Settings, Deploy keys. GitLab: Settings, Repository, Deploy keys.', copyKey: 'Copy key',
  });
  /** `children`: what follows once the Git host has the key. */
  let { value, children }: { value: string; children?: Snippet } = $props();
</script>

<Section title={t('key')} text={t('keyText')}>
  <div class="grid gap-2 p-4">
    <p class="rounded-md border border-border bg-surface-2 p-2 font-mono text-xs break-all select-all">{value}</p>
    <div class="flex flex-wrap items-center justify-between gap-2"><p class="text-xs text-muted">{t('keyWhere')}</p><CopyButton {value} label={t('copyKey')} text /></div>
    {@render children?.()}
  </div>
</Section>
