<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { tick } from 'svelte';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { ApiError } from '#lib/api/client.ts';
  import { isCountry } from '#lib/features/firewall/countries.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { motion } from '#lib/motion.svelte.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import { attacksOptions, attemptsOf, KINDS, kindName, PERIODS, routesOf, type Attacks, type Period } from './attacks.ts';
  import CountryTable from './CountryTable.svelte';
  import PlaceForm from './PlaceForm.svelte';
  import SourceTable from './SourceTable.svelte';
  import { centreOf, type Place } from './world.ts';
  import WorldMap from './WorldMap.svelte';

  const t = messages('security.attacks', {
    title: 'Attack map', total: '{attempts} attempts from one country|{attempts} attempts from {count} countries', single: 'One attempt from one country', nowhere: 'One attempt from an unknown country|{count} attempts from unknown countries',
    replay: 'The curves replay the counts of this time. They are not live.', noCurves: 'Without the place of the server the map shows no curves.', period: 'Time', hour: '1 hour', day: '24 hours', week: '7 days',
    place: 'Place of the server', pause: 'Pause', play: 'Play', map: 'World map with curves from the countries of the attackers to this server. The table below has the same numbers.',
    none: 'Nobody tried to get in', noneText: 'The logs of this time show no failed sign-in and no search for holes.', noneTextNoWeb: 'The logs of this time show no failed sign-in.',
    preparing: 'The list of countries is not ready yet', retry: 'Try again', firewall: 'Open the firewall',
    noWeb: 'Searches for holes in websites are not counted, because fail2ban does not block them on this server. You can switch that on under Firewall, Blocked addresses.',
    cut: 'The logs of this time are longer than what the panel reads at once. The real numbers are higher.',
    source: 'Read from the logs when you open this page and not stored. The country says where a network is registered, not where a person is.',
  });
  const NAMES = { 1: 'hour', 24: 'day', 168: 'week' } as const;
  const LINES = { ssh: 'bg-mark', panel: 'bg-warning', web: 'bg-fg' } as const;
  const placeFormId = $props.id();

  const hours = $derived<Period>(PERIODS.find((period) => String(period) === page.url.searchParams.get('hours')) ?? 24);
  const query = createQuery(() => attacksOptions(hours));
  const data = $derived(query.data);
  const routes = $derived(routesOf(data?.countries ?? []));
  const saved = $derived(data && (data.place ?? centreOf(data.home)));
  const preparing = $derived(query.error instanceof ApiError && query.error.status === 409 ? query.error : undefined);

  /** Until somebody presses the button, the wish for less motion decides. */
  let wish = $state<boolean>();
  const paused = $derived(wish ?? !motion.on);

  /** Opened or closed by hand; without a known place the form is open by itself. */
  let asked = $state<boolean>();
  const placing = $derived(data !== undefined && routes.length > 0 && allowed('setAttackPlace') && (asked ?? !saved));
  let draft = $state<{ lat: number | null | undefined; lon: number | null | undefined }>({ lat: undefined, lon: undefined });
  const home = $derived<Place | undefined>(placing && draft.lat != null && draft.lon != null ? { lat: draft.lat, lon: draft.lon } : saved);
  let placeButton = $state<HTMLElement>();
  let chosen = $state(false);

  const heading = $derived.by(() => {
    if (!data?.countries.length) return t('title');
    const attempts = data.countries.reduce((sum, country) => sum + attemptsOf(country), 0);
    const count = data.countries.filter(({ code }) => isCountry(code)).length;
    if (!count) return t('nowhere', { count: attempts });
    return attempts === 1 ? t('single') : t('total', { attempts, count });
  });

  function show(period: Period) {
    chosen = true;
    void goto(`?hours=${period}`, { replace: true, reset: false });
  }
  function openPlace() {
    draft = { lat: saved?.lat, lon: saved?.lon };
    asked = true;
  }
  async function closePlace() {
    asked = false;
    await tick();
    placeButton?.focus();
  }
  function keepPlace(place: Place) {
    // The numbers stay the same, so the logs aren't read again.
    queryClient.setQueriesData<Attacks>({ queryKey: keys.attacks.all }, (old) => old && { ...old, place });
    void closePlace();
  }
</script>

{#snippet actions()}
  <div class="flex flex-wrap items-center gap-2">
    <div class="segmented" role="group" aria-label={t('period')}>
      {#each PERIODS as period (period)}<button type="button" aria-pressed={period === hours} onclick={() => show(period)}>{t(NAMES[period])}</button>{/each}
    </div>
    {#if routes.length}
      {#if allowed('setAttackPlace')}<button type="button" class="btn btn-sm" bind:this={placeButton} aria-expanded={placing} aria-controls={placing ? placeFormId : undefined} onclick={() => (placing ? closePlace() : openPlace())}>{t('place')}</button>{/if}
      {#if saved}<button type="button" class="btn btn-sm" onclick={() => (wish = !paused)}><Icon name={paused ? 'play' : 'pause'} />{paused ? t('play') : t('pause')}</button>{/if}
    {/if}
  </div>
{/snippet}

<p class="sr-only" role="status">{chosen && data && !query.isPlaceholderData ? heading : ''}</p>
<Section title={heading} text={routes.length ? (home ? t('replay') : t('noCurves')) : undefined} {actions}>
  {#if data}
    <div class="transition-opacity {query.isPlaceholderData ? 'opacity-60' : ''}" aria-busy={query.isPlaceholderData}>
      {#if data.countries.length}
        {#if placing}<PlaceForm id={placeFormId} bind:draft unknown={!saved} onsaved={keepPlace} oncancel={closePlace} />{/if}
        <WorldMap label={t('map')} {routes} {home} {paused} onpick={placing ? (place) => (draft = place) : undefined} />
        <ul class="flex flex-wrap gap-x-5 gap-y-1.5 px-4 py-3.5 text-[13px]">
          {#each KINDS.filter((kind) => kind !== 'web' || data.web) as kind (kind)}<li><span class="me-2 inline-block h-[3px] w-[18px] rounded-[2px] align-middle {LINES[kind]}"></span>{kindName(kind)}</li>{/each}
        </ul>
      {:else}
        <EmptyState icon="shield" title={t('none')} text={data.web ? t('noneText') : t('noneTextNoWeb')} heading="h3" />
      {/if}
    </div>
  {:else if preparing}
    <EmptyState icon="timer" title={t('preparing')} text={preparing.message} heading="h3">
      <button type="button" class="btn btn-sm" disabled={query.isFetching} onclick={() => query.refetch()}><Icon name="refresh" class={query.isFetching ? 'spin' : ''} />{t('retry')}</button>
    </EmptyState>
  {:else if query.isError}
    <ErrorState error={query.error} retry={() => query.refetch()} />
  {:else}
    <Skeleton class="aspect-5/2" />
  {/if}
</Section>

{#if data}
  {#if !data.web}<Notice>{t('noWeb')} {#if allowed('listBans')}<a class="link" href="/firewall?tab=bans">{t('firewall')}</a>{/if}</Notice>{/if}
  {#if data.truncated}<Notice type="warning">{t('cut')}</Notice>{/if}
  {#if data.countries.length}
    <div class="grid items-start gap-4 lg:grid-cols-2">
      <CountryTable countries={data.countries} />
      <SourceTable sources={data.sources} />
    </div>
  {/if}
  <p class="max-w-prose text-[13px] text-muted">{t('source')}</p>
{/if}
