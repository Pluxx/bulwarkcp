<script lang="ts">
  import { date } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { session } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Logo from '#lib/ui/Logo.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import SearchField from '#lib/ui/SearchField.svelte';
  import changelog from '../../../../../CHANGELOG.md?raw';
  import { countEntries, markMatches, parseChangelog, searchChangelog } from './changelog.ts';

  const t = messages('about', {
    title: 'About', text: 'A hosting panel for one server.', version: 'Version {version}', licence: 'Licence', source: 'Source code',
    changelog: 'Changelog', english: 'The entries are in English.', search: 'Search the changelog', found: 'Entries found: {count}', none: 'Nothing found', noneText: 'Try another word or the number of a version.',
    current: 'Installed', unreleased: 'Not released yet', General: 'General', Changes: 'Changes', 'Bug fixes': 'Bug fixes', Security: 'Security',
  });
  const versions = parseChangelog(changelog);
  let search = $state('');
  const shown = $derived(searchChangelog(versions, search));
  const installed = $derived(session.info?.version);
</script>

{#snippet marked(text: string)}{#each markMatches(text, search) as piece, i (i)}{#if piece.match}<mark>{piece.text}</mark>{:else}{piece.text}{/if}{/each}{/snippet}

<PageHeader title={t('title')} />
<Page>
  <section class="flex flex-wrap items-center gap-x-4 gap-y-3" aria-label="BulwarkCP">
    <Logo />
    <div class="min-w-0">
      <p class="font-semibold">BulwarkCP{#if installed}<span class="ms-2 font-normal text-muted">{t('version', { version: installed })}</span>{/if}</p>
      <p class="text-[13px] text-muted">{t('text')}</p>
    </div>
    <dl class="flex flex-wrap gap-x-6 gap-y-1 text-[13px] sm:ms-auto">
      <div class="flex gap-2"><dt class="text-muted">{t('licence')}</dt><dd>Apache License 2.0</dd></div>
      <div class="flex gap-2"><dt class="text-muted">{t('source')}</dt><dd><a class="link" href="https://github.com/Pluxx/bulwarkcp" target="_blank" rel="noopener noreferrer">github.com/Pluxx/bulwarkcp</a></dd></div>
    </dl>
  </section>

  <section class="grid gap-4" aria-labelledby="changelog">
    <div class="flex flex-wrap items-end justify-between gap-3">
      <div>
        <h2 id="changelog" class="text-[15px] font-semibold">{t('changelog')}</h2>
        <p class="text-[13px] text-muted">{t('english')}</p>
      </div>
      <SearchField label={t('search')} bind:value={search} class="w-full sm:w-72" />
    </div>
    <p class="text-[13px] text-muted {search.trim() ? '' : 'sr-only'}" role="status">{search.trim() ? t('found', { count: countEntries(shown) }) : ''}</p>
    {#each shown as { version, day, sections } (version)}
      <article class="card grid gap-3 p-4" aria-labelledby="v{version}">
        <h3 id="v{version}" class="flex flex-wrap items-baseline gap-x-3 text-[14px] font-semibold">
          <span>{@render marked(version)}</span>
          <span class="text-xs font-normal text-muted">{day ? date(Date.parse(`${day}T12:00:00Z`) / 1000) : t('unreleased')}</span>
          {#if version === installed}<span class="text-xs font-normal text-accent">{t('current')}</span>{/if}
        </h3>
        {#each sections as { name, entries } (name)}
          <div class="grid gap-1 sm:grid-cols-[7rem_minmax(0,1fr)] sm:gap-4">
            <h4 class="text-[13px] font-medium text-muted">{@render marked(t(name))}</h4>
            <ul lang="en" class="grid list-disc gap-1 ps-4 text-[13px]">
              {#each entries as entry (entry)}<li>{@render marked(entry)}</li>{/each}
            </ul>
          </div>
        {/each}
      </article>
    {:else}
      <EmptyState icon="search" title={t('none')} text={t('noneText')} />
    {/each}
  </section>
</Page>
