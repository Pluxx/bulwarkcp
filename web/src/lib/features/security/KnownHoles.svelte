<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { jobOver, startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Section from '#lib/ui/Section.svelte';
  import State from '#lib/ui/State.svelte';
  import Switch from '#lib/ui/Switch.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';

  type Hole = Schemas['KnownHole'];
  const t = messages('security.holes', {
    title: 'Known holes in PHP packages', about: 'Once a day, the panel compares the packages of TYPO3, Symfony, Drupal and other Composer projects with the public list of security holes.',
    sends: 'For this, packagist.org gets the names of the packages that come from there, and the address of this server. It gets no names of sites, versions or private packages.',
    toggle: 'Look for known holes once a day', check: 'Check now', none: 'No Composer project has been found yet.', private: 'No package comes from packagist.org, so none could be checked.', fine: 'No known holes in {count} packages.', checked: 'Checked',
    severity: 'Severity', package: 'Package', installed: 'Installed', fixed: 'Fixed in', hole: 'Hole', open: 'Not known', newTab: '(opens in a new tab)',
    update: 'To close them, update the packages with Composer on a copy first, or through your deployment.',
  });
  const severity = messages('security.severity', { critical: 'Critical', high: 'High', medium: 'Medium', low: 'Low', unknown: 'Not known' });
  const RANK = { critical: 0, high: 1, medium: 2, unknown: 3, low: 4 } as const;
  const LOOK = { critical: 'critical', high: 'critical', medium: 'warning', low: 'info', unknown: 'unknown' } as const;

  const query = createQuery(() => ({ queryKey: keys.holes, queryFn: () => ok(api.GET('/security/holes')) }));
  const refresh = () => queryClient.invalidateQueries({ queryKey: keys.security });
  let busy = $state(false);
  async function run(action: () => Promise<unknown>) {
    busy = true;
    await attempt(async () => { await action(); await refresh(); });
    busy = false;
  }
  const toggle = (enabled: boolean) => run(() => ok(api.PUT('/security/holes', { body: { enabled } })));
  const check = () => run(async () => jobOver(await startJob(ok(api.POST('/security/holes')))));

  const sorted = (holes: Hole[]) => holes.toSorted((a, b) => RANK[a.severity] - RANK[b.severity] || a.package.localeCompare(b.package));
  const columns: Column<Hole>[] = [
    { key: 'severity', label: t('severity'), cell: level },
    { key: 'package', label: t('package'), cell: name },
    { key: 'version', label: t('installed'), value: ({ version }) => version, from: 'sm' },
    { key: 'fixed_in', label: t('fixed'), value: ({ fixed_in }) => fixed_in || t('open'), from: 'sm' },
    { key: 'title', label: t('hole'), cell: title, from: 'md' },
  ];
</script>

{#snippet level(hole: Hole)}<State state={LOOK[hole.severity]} label={severity(hole.severity)} />{/snippet}
{#snippet name(hole: Hole)}<span class="font-mono break-all">{hole.package}</span>{/snippet}
{#snippet title(hole: Hole)}{#if hole.link}<a class="link" href={hole.link} target="_blank" rel="noopener noreferrer">{hole.title} <span class="sr-only">{t('newTab')}</span></a>{:else}{hole.title}{/if}{/snippet}

<div id="holes" class="scroll-mt-20">
<Load {query} rows={3}>
  {#snippet children({ enabled, sites })}
    <Section title={t('title')}>
      {#snippet actions()}
        {#if enabled && allowed('checkKnownHoles')}<button type="button" class="btn btn-sm" disabled={busy} onclick={check}><Icon name={busy ? 'loader' : 'refresh'} class={busy ? 'spin' : ''} />{t('check')}</button>{/if}
        {#if allowed('setKnownHoles')}<Switch label={t('toggle')} checked={enabled} disabled={busy} onchange={toggle} />{/if}
      {/snippet}
      <div class="grid gap-4 p-4">
        <div class="grid max-w-2xl gap-2 text-[13px] text-muted"><p>{t('about')}</p><p>{t('sends')}</p></div>
        {#if enabled && !sites.length}<p class="text-[13px]">{t('none')}</p>{/if}
        {#if sites.some(({ holes }) => holes.length)}<p class="max-w-2xl text-[13px]">{t('update')}</p>{/if}
        {#each sites as site (site.site_id)}
          <div class="grid gap-2">
            <div class="flex flex-wrap items-baseline gap-x-3">
              <h3 class="text-[13px] font-semibold"><a class="link" href="/sites/{site.site_id}">{site.name}</a></h3>
              <p class="text-xs text-muted">{t('checked')} <Time at={site.checked_at} /></p>
            </div>
            {#if site.holes.length}<Table label="{t('title')}: {site.name}" rows={sorted(site.holes)} {columns} key={(hole) => `${hole.package} ${hole.title}`} step={20} />
            {:else if !site.packages}<p class="text-[13px]">{t('private')}</p>
            {:else}<p class="flex items-center gap-1.5 text-[13px]"><Icon name="circle-check" class="text-success" />{t('fine', { count: site.packages })}</p>{/if}
          </div>
        {/each}
      </div>
    </Section>
  {/snippet}
</Load>
</div>
