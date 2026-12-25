<script lang="ts">
  import { isFull, storageFull, storageText, type Account } from '#lib/features/customer/limits.ts';
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import type { IconName } from '#lib/ui/icons.ts';
  import Section from '#lib/ui/Section.svelte';

  const t = messages('overview.usage', {
    title: 'Usage', text: 'What you use and what an admin has set as your limits', sites: 'Sites', databases: 'Databases', storage: 'Storage', of: '{used} of {total}', full: 'Limit reached',
    trash: 'Sites in the trash count too.', backups: 'Of that backups: {size}', measured: 'Files, databases and backups, as last measured.',
  });
  let { account }: { account: Account } = $props();
  type Row = { label: string; icon: IconName; text: string; used: number; total: number; full: boolean; notes: string[] };
  const amount = (what: 'sites' | 'databases', icon: IconName, notes: string[]): Row => ({ label: t(what), icon, text: t('of', { used: account[what], total: account.limits[what] }), used: account[what], total: account.limits[what], full: isFull(account, what), notes });
  const rows = $derived<Row[]>([
    amount('sites', 'globe', [t('trash')]),
    amount('databases', 'database', []),
    { label: t('storage'), icon: 'hard-drive', text: storageText(account), used: account.disk_bytes, total: account.limits.disk_mb * 1024 ** 2, full: storageFull(account), notes: [t('backups', { size: bytes(account.backup_bytes) }), t('measured')] },
  ]);
</script>

<Section title={t('title')} text={t('text')}>
  <ul class="grid gap-x-8 gap-y-5 border-t border-border p-4 sm:grid-cols-3">
    {#each rows as { label, icon, text, used, total, full, notes } (label)}
      <li class="min-w-0">
        <h3 class="flex items-center gap-1.5 text-xs text-muted"><Icon name={icon} class="size-3.5" />{label}</h3>
        <p class="mt-0.5 text-[15px] font-semibold tabular-nums">{text}</p>
        {#if total}<progress class="meter {used / total >= 0.9 ? 'is-high' : ''}" max={total} value={Math.min(used, total)} aria-label={label}></progress>{/if}
        {#if full}<p class="mt-1 flex items-center gap-1 text-xs text-warning"><Icon name="triangle-alert" class="size-3" />{t('full')}</p>{/if}
        {#each notes as note (note)}<p class="mt-1 text-xs text-muted">{note}</p>{/each}
      </li>
    {/each}
  </ul>
</Section>
