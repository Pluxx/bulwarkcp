<script lang="ts">
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import { filterRows } from '#lib/ui/rows.ts';

  const t = messages('sites.picker', { search: 'Find a site', sites: 'Sites', current: 'Open now', none: 'No site matches', more: 'one more site, type to find it|{count} more sites, type to find them' });
  type Row = Schemas['SiteSummary'];
  let { sites, current, onchoose }: { sites: readonly Row[]; current: number; onchoose: (id: number) => void } = $props();
  const uid = $props.id();

  /** More than this is found by typing. */
  const MOST = 100;
  let query = $state('');
  // The list lives as long as it is open.
  // svelte-ignore state_referenced_locally
  let selected = $state(Math.max(0, sites.slice(0, MOST).findIndex(({ id }) => id === current)));
  const found = $derived(filterRows(sites, ({ domain, name }) => [domain, name], query));
  const shown = $derived(found.slice(0, MOST));

  function onkeydown(event: KeyboardEvent) {
    if (event.isComposing) return;
    const step = { ArrowDown: 1, ArrowUp: -1 }[event.key];
    if (step && shown.length) {
      event.preventDefault();
      selected = (selected + step + shown.length) % shown.length;
      reveal();
    } else if (event.key === 'Enter') {
      event.preventDefault();
      const site = shown[selected];
      if (site) onchoose(site.id);
    }
  }
  const reveal = () => document.getElementById(`${uid}-${selected}`)?.scrollIntoView({ block: 'nearest' });
  function start(input: HTMLInputElement) {
    input.autofocus = true; // when it opens again before it has faded out
    input.focus();
    reveal();
  }
</script>

<div class="flex max-h-[min(24rem,60dvh)] w-80 max-w-full flex-col">
  <div class="p-2">
    <input
      class="input input-sm" type="search" role="combobox" aria-expanded="true" aria-controls="{uid}-list" aria-autocomplete="list" aria-label={t('search')} aria-activedescendant={shown.length ? `${uid}-${selected}` : undefined}
      placeholder={t('search')} autocomplete="off" spellcheck="false" maxlength="100" bind:value={query} oninput={() => (selected = 0)} {onkeydown} {@attach start}
    />
  </div>
  <ul id="{uid}-list" role="listbox" aria-label={t('sites')} class="min-h-0 overflow-y-auto px-1 pb-1">
    {#each shown as site, i (site.id)}
      <!-- svelte-ignore a11y_click_events_have_key_events -->
      <li id="{uid}-{i}" role="option" aria-selected={i === selected} class="menu-item cursor-pointer" onclick={() => onchoose(site.id)} onpointermove={() => (selected = i)}>
        <Icon name="globe" /><span class="min-w-0 flex-1 truncate">{site.domain}</span>{#if site.id === current}<Icon name="check" /><span class="sr-only">{t('current')}</span>{/if}
      </li>
    {/each}
  </ul>
  <p class="px-3 text-xs text-muted {shown.length && found.length === shown.length ? 'sr-only' : 'pb-3'}" role="status">{!shown.length ? t('none') : found.length > shown.length ? t('more', { count: found.length - shown.length }) : ''}</p>
</div>
