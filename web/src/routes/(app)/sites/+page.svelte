<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { tick } from 'svelte';
  import { page } from '$app/state';
  import CreateSite from '#lib/features/sites/CreateSite.svelte';
  import PhpVersionDialog from '#lib/features/sites/PhpVersionDialog.svelte';
  import SiteTable from '#lib/features/sites/SiteTable.svelte';
  import { sitesOptions } from '#lib/features/sites/queries.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';

  const t = messages('sites', { title: 'Sites', trash: 'Trash', none: 'No sites yet', noneText: 'A site is a domain with its own folder, system user and limits.', noAccess: 'You have no access to a site yet. An admin can grant it.', chosen: '{count} chosen', php: 'Change PHP version…', clear: 'Clear' });
  const query = createQuery(() => sitesOptions());
  let chosen = $state<(number | string)[] | undefined>(allowed('changePhpVersion') ? [] : undefined);
  const picked = $derived(query.data?.filter(({ id }) => chosen?.includes(id)) ?? []);
  let changing = $state(false);
  let main = $state<HTMLElement>();
  /** The buttons for the choice disappear with it; the filter stays. */
  async function keepFocus() {
    await tick();
    if (!document.activeElement || document.activeElement === document.body) main?.querySelector<HTMLElement>('input[type="search"]')?.focus();
  }
</script>

<PageHeader title={t('title')} count={query.data?.length}>
  {#snippet actions()}
    <a class="btn btn-ghost btn-sm" href="/sites/trash"><Icon name="trash" />{t('trash')}</a>
    <CreateSite class="btn-sm" />
  {/snippet}
</PageHeader>
{#snippet choice()}
  <span class="text-[13px]" role="status">{t('chosen', { count: picked.length })}</span>
  <button type="button" class="btn btn-ghost btn-sm" onclick={() => { chosen = []; void keepFocus(); }}>{t('clear')}</button>
  <button type="button" class="btn btn-sm" onclick={() => (changing = true)}><Icon name="code" />{t('php')}</button>
{/snippet}
<Page>
  <div class="contents" bind:this={main}>
  <Load {query} rows={8}>
    {#snippet children(sites)}
      <SiteTable {sites} bind:chosen toolbar={picked.length ? choice : undefined} largest={page.url.searchParams.get('sort') === 'disk'}>
        {#snippet empty()}
          <EmptyState icon="globe" title={t('none')} text={allowed('createSite') ? t('noneText') : t('noAccess')}>
            <CreateSite />
          </EmptyState>
        {/snippet}
      </SiteTable>
    {/snippet}
  </Load>
  </div>
</Page>
{#if changing}<PhpVersionDialog sites={picked} onclose={() => { changing = false; void keepFocus(); }} ondone={() => (chosen = [])} />{/if}
