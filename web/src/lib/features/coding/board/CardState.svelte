<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import State from '#lib/ui/State.svelte';
  import Time from '#lib/ui/Time.svelte';
  import type { Card, Place } from './board.ts';

  const t = messages('coding.board.state', { working: 'At work', asks: 'Asks for you', quiet: 'Maybe finished', ended: 'Its console has ended', done: 'Done', started: 'Started:' });
  let { card, place }: { card: Card; place: Place } = $props();
  const SIGNS = { asks: 'warning', quiet: 'info', ended: 'stopped' };
</script>

{#if card.state !== 'todo'}
  <p class="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted">
    {#if place.reason}<State state={SIGNS[place.reason]} label={t(place.reason)} />{:else}<State state={place.column === 'done' ? 'done' : 'running'} label={t(place.column === 'done' ? 'done' : 'working')} />{/if}
    <span class="flex flex-wrap gap-x-1">{#if card.state === 'started'}<span>{t('started')}</span>{/if}<Time at={card.state === 'done' ? card.done_at : card.started_at} /></span>
  </p>
{/if}
