<script lang="ts">
  import { countryName, isCountry } from '#lib/features/firewall/countries.ts';
  import Flag from '#lib/features/firewall/Flag.svelte';
  import { number } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Section from '#lib/ui/Section.svelte';
  import { attemptsOf, KINDS, type Country } from './attacks.ts';

  const t = messages('security.attacks.countries', {
    title: 'Countries', country: 'Country', share: 'Share', attempts: 'Attempts', unknown: 'Unknown country', ssh: 'SSH: {number}', panel: 'Panel: {number}', web: 'Holes: {number}',
    all: 'Show one more country|Show {count} more countries', fewer: 'Show fewer',
  });
  /** The rest is behind a button. */
  const FIRST = 10;
  let { countries }: { countries: readonly Country[] } = $props();
  const id = $props.id();
  let whole = $state(false);
  const most = $derived(Math.max(...countries.map(attemptsOf)));
  const total = $derived(countries.reduce((sum, country) => sum + attemptsOf(country), 0));
</script>

<Section title={t('title')}>
  <table {id} class="table-grid" aria-label={t('title')}>
    <thead><tr><th scope="col">{t('country')}</th><th scope="col" class="w-2/5 max-sm:w-1/4">{t('share')}</th><th scope="col" class="num">{t('attempts')}</th></tr></thead>
    <tbody>
      {#each whole ? countries : countries.slice(0, FIRST) as country (country.code)}
        {const attempts = $derived(attemptsOf(country))}
        <tr>
          <td>
            <span class="flex items-center gap-2"><Flag code={country.code} named />{isCountry(country.code) ? countryName(country.code) : t('unknown')}</span>
            <span class="flex flex-wrap gap-x-3 text-xs text-muted">{#each KINDS.filter((kind) => country[kind]) as kind (kind)}<span>{t(kind, { number: country[kind] })}</span>{/each}</span>
          </td>
          <td>
            <span class="sr-only">{number((attempts / total) * 100, 1)} %</span>
            <div class="h-[19px] overflow-hidden rounded-[2px] bg-surface-3" aria-hidden="true"><div class="h-full bg-(--o-bar)" style:width="{(attempts / most) * 100}%"></div></div>
          </td>
          <td class="num">{number(attempts)}</td>
        </tr>
      {/each}
    </tbody>
  </table>
  {#if countries.length > FIRST}
    <div class="border-t border-border p-2"><button type="button" class="btn btn-sm" aria-expanded={whole} aria-controls={id} onclick={() => (whole = !whole)}>{whole ? t('fewer') : t('all', { count: countries.length - FIRST })}</button></div>
  {/if}
</Section>
