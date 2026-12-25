<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import type { Schemas } from '#lib/api/types.ts';
  import { softwareOptions } from '#lib/features/system/queries.ts';
  import UpdatesDialog from '#lib/features/system/UpdatesDialog.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import Time from '#lib/ui/Time.svelte';

  type Program = Schemas['Program'];
  const t = messages('overview.software', {
    title: 'Versions', fine: 'Everything is up to date', waiting: 'one update available|{count} updates available', unsupported: 'one version without support|{count} versions without support', unchecked: 'Not checked for updates yet', checked: 'Checked',
    program: 'Service', installed: 'Installed', newest: 'Newest', current: 'Up to date', security: 'Security', end: 'No longer supported', updates: 'Updates',
  });
  const query = createQuery(softwareOptions);
  let updating = $state(false);
  const rank = (p: Program) => (p.offered ? (p.security ? 0 : 1) : p.end_of_life ? 2 : 3);
  /** What needs attention first. */
  const sorted = (programs: Program[]) => programs.toSorted((a, b) => rank(a) - rank(b));
</script>

<Section title={t('title')}>
  {#snippet actions()}<button type="button" class="btn btn-sm" onclick={() => (updating = true)}>{t('updates')}</button>{/snippet}
  <Load {query}>
    {#snippet loading()}<Skeleton class="m-4 h-56" />{/snippet}
    {#snippet children({ programs, checked_at })}
      {const waiting = $derived(programs.filter((p) => p.offered).length)}
      {const ended = $derived(programs.filter((p) => p.end_of_life).length)}
      <p class="flex flex-wrap items-center gap-x-2 gap-y-0.5 px-4 pb-3 text-[13px]">
        {#if waiting || ended}<span class="flex gap-2 font-medium"><Icon name="triangle-alert" class="mt-0.5 text-warning" />{[waiting && t('waiting', { count: waiting }), ended && t('unsupported', { count: ended })].filter(Boolean).join(', ')}</span>
        {:else if checked_at}<Icon name="circle-check" class="text-success" /><span class="font-medium">{t('fine')}</span>{/if}
        <span class="text-xs text-muted">{#if checked_at}{t('checked')} <Time at={checked_at} />{:else}{t('unchecked')}{/if}</span>
      </p>
      <table class="w-full border-t border-border text-[13px]">
        <thead class="sr-only"><tr><th scope="col">{t('program')}</th><th scope="col">{t('installed')}</th><th scope="col">{t('newest')}</th></tr></thead>
        <tbody class="divide-y divide-border">
          {#each sorted(programs) as program (program.id)}
            <tr>
              <th scope="row" class="py-1.5 ps-4 pe-2 text-start font-medium">{program.name}</th>
              <td class="px-2 py-1.5 font-mono text-xs break-all">{program.installed}</td>
              <td class="py-1.5 ps-2 pe-4 text-end">
                {#if program.offered}
                  <span class="inline-flex flex-wrap items-center justify-end gap-x-1.5 font-mono text-xs break-all"><Icon name="arrow-up" class="size-3 text-warning" />{program.offered}</span>
                  {#if program.security}<span class="badge badge-warning">{t('security')}</span>{/if}
                {:else if !program.end_of_life && checked_at}<span class="inline-flex items-center gap-1 text-xs text-muted"><Icon name="check" class="size-3.5 text-success" />{t('current')}</span>{/if}
                {#if program.end_of_life}<a class="badge badge-warning" href="/system">{t('end')}</a>{/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/snippet}
  </Load>
</Section>
{#if updating}<UpdatesDialog programs={query.data?.programs.filter((p) => p.offered) ?? []} onclose={() => (updating = false)} />{/if}
