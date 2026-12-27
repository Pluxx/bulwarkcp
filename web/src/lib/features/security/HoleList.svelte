<script lang="ts">
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { byRank, severityWord, type Hole } from './holes.ts';

  const t = messages('security.holeList', { checked: 'Checked', severity: 'Severity', installed: 'Installed', fixed: 'Fixed in', hole: 'Hole', open: 'Not known', newTab: '(opens in a new tab)' });
  const LOOK = { critical: 'critical', high: 'critical', medium: 'warning', low: 'info', unknown: 'unknown' } as const;
  type Props = {
    title: string;
    sites: Schemas['SiteHoles'][];
    /** What a hole is in. */
    subject: string;
    /** Said of a site without holes, by how many were checked. */
    fine: (count: number) => string;
    unchecked: string;
  };
  let { title, sites, subject, fine, unchecked }: Props = $props();
  const columns = $derived<Column<Hole>[]>([
    { key: 'severity', label: t('severity'), cell: level },
    { key: 'package', label: subject, cell: name },
    { key: 'version', label: t('installed'), value: ({ version }) => version, from: 'sm' },
    { key: 'fixed_in', label: t('fixed'), value: ({ fixed_in }) => fixed_in || t('open'), from: 'sm' },
    { key: 'title', label: t('hole'), cell: about, from: 'md' },
  ]);
</script>

{#snippet level(hole: Hole)}<State state={LOOK[hole.severity]} label={severityWord(hole.severity)} />{/snippet}
{#snippet name(hole: Hole)}<span class="font-mono break-words">{hole.package}</span>{/snippet}
{#snippet about(hole: Hole)}<span class="block min-w-44 whitespace-normal">{#if hole.link}<a class="link" href={hole.link} target="_blank" rel="noopener noreferrer">{hole.title} <span class="sr-only">{t('newTab')}</span></a>{:else}{hole.title}{/if}</span>{/snippet}

{#each sites as site (site.site_id)}
  <div class="grid gap-2">
    <div class="flex flex-wrap items-baseline gap-x-3">
      <h3 class="text-[13px] font-semibold"><a class="link" href="/sites/{site.site_id}">{site.name}</a></h3>
      <p class="text-xs text-muted">{t('checked')} <Time at={site.checked_at} /></p>
    </div>
    {#if site.holes.length}<Table label="{title}: {site.name}" rows={byRank(site.holes)} {columns} key={(hole) => `${hole.package} ${hole.title}`} step={20} />
    {:else if !site.packages}<p class="text-[13px]">{unchecked}</p>
    {:else}<p class="flex items-center gap-1.5 text-[13px]"><Icon name="circle-check" class="text-success" />{fine(site.packages)}</p>{/if}
  </div>
{/each}
