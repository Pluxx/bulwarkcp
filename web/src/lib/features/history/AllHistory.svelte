<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { sitesOptions } from '#lib/features/sites/queries.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Notice from '#lib/ui/Notice.svelte';
  import HistoryList from './HistoryList.svelte';
  import { kindName, KINDS, type Filter, type Kind } from './history.ts';

  const t = messages('history.all', { kind: 'Kind', allKinds: 'All settings', site: 'Site', allSites: 'All sites', one: 'Only the changes of one object are shown.', clear: 'Show all changes' });
  const sites = createQuery(() => sitesOptions());
  /** The filter is in the address, so that other pages can link to it. */
  const filter = $derived.by<Filter>(() => {
    const { searchParams: asked } = page.url;
    const [kind, site, object] = [asked.get('kind') ?? '', Number(asked.get('site')), Number(asked.get('object'))];
    return { ...(Object.hasOwn(KINDS, kind) && { kind: kind as Kind }), ...(site > 0 && { site }), ...(object > 0 && { object }) };
  });
  const change = (next: Record<string, string>) => {
    const asked = new URLSearchParams(Object.entries(next).filter(([, value]) => value));
    void goto(`${page.url.pathname}${asked.size ? `?${asked}` : ''}`, { replace: true, reset: false });
  };
  const chosen = (): Record<string, string> => ({ kind: filter.kind ?? '', site: filter.site ? String(filter.site) : '' });
  const clear = () => change({});
</script>

<div class="flex flex-wrap items-center gap-2">
  <select class="select input-sm w-44" aria-label={t('kind')} value={filter.kind ?? ''} onchange={(event) => change({ ...chosen(), kind: event.currentTarget.value })}>
    <option value="">{t('allKinds')}</option>
    {#each Object.keys(KINDS) as Kind[] as kind (kind)}<option value={kind}>{kindName(kind)}</option>{/each}
  </select>
  <select class="select input-sm w-44" aria-label={t('site')} value={String(filter.site ?? '')} onchange={(event) => change({ ...chosen(), site: event.currentTarget.value })}>
    <option value="">{t('allSites')}</option>
    {#each sites.data ?? [] as { id, name } (id)}<option value={String(id)}>{name}</option>{/each}
  </select>
</div>
{#if filter.object}<Notice>{t('one')} <button type="button" class="link" onclick={clear}>{t('clear')}</button></Notice>{/if}
<div><HistoryList {filter} reset={Object.keys(filter).length ? { label: t('clear'), run: clear } : undefined} /></div>
