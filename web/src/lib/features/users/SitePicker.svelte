<script lang="ts" generics="Id extends number | string">
  import { createQuery } from '@tanstack/svelte-query';
  import type { Schemas } from '#lib/api/types.ts';
  import { sitesOptions } from '#lib/features/sites/queries.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import { filterRows } from '#lib/ui/rows.ts';

  const t = messages('users.sites', { filter: 'Filter sites', none: 'There are no sites yet.', noMatch: 'No site matches the filter.', chosen: '{count} chosen' });
  type Site = Schemas['SiteSummary'];
  type Props = { label: string; chosen: Id[]; idOf: (site: Site) => Id; help?: string; error?: string };
  /** Check boxes for some of the sites. */
  let { label, chosen = $bindable(), idOf, help, error }: Props = $props();
  const uid = $props.id();
  const query = createQuery(() => sitesOptions());
  let text = $state('');
  const toggle = (id: Id, on: boolean) => (chosen = on ? [...chosen, id] : chosen.filter((other) => other !== id));
</script>

<fieldset class="min-w-0" aria-describedby={error ? `${uid}-error` : undefined}>
  <legend class="label">{label} <span class="font-normal text-subtle">{t('chosen', { count: chosen.length })}</span></legend>
  {#if help}<p class="help mt-0 mb-1.5">{help}</p>{/if}
  <div class="border {error ? 'border-danger' : 'border-border-strong'}">
    <Load {query} rows={3}>
      {#snippet children(sites)}
        {#if sites.length > 8}<div class="border-b border-border p-2"><input type="search" class="input input-sm" placeholder={t('filter')} aria-label={t('filter')} bind:value={text} /></div>{/if}
        <ul class="max-h-52 overflow-y-auto px-3 py-1.5">
          {#each filterRows(sites, (site) => [site.name, site.domain], text) as site (site.id)}
            <li>
              <label class="flex min-h-7 items-center gap-2 text-[13px]">
                <input type="checkbox" class="checkbox" aria-invalid={error ? 'true' : undefined} checked={chosen.includes(idOf(site))} onchange={(event) => toggle(idOf(site), event.currentTarget.checked)} />
                <span class="min-w-0 truncate">{site.domain}</span><span class="ms-auto font-mono text-xs text-subtle">{site.name}</span>
              </label>
            </li>
          {:else}<li class="py-1 text-[13px] text-muted">{t(sites.length ? 'noMatch' : 'none')}</li>{/each}
        </ul>
      {/snippet}
    </Load>
  </div>
  {#if error}<p id="{uid}-error" class="mt-1 flex items-start gap-1 text-xs text-danger"><Icon name="circle-alert" class="mt-px size-3.5" />{error}</p>{/if}
</fieldset>
