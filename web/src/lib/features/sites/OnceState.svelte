<script lang="ts">
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import State from '#lib/ui/State.svelte';
  import { onceState } from './schedule.ts';

  const t = messages('sites.once', { ran: 'Done', over: 'Missed', never: 'Does not run again' });
  /** Of a command that runs only once and whose time is over. */
  let { cron }: { cron: Schemas['CronJob'] } = $props();
  const state = $derived(onceState(cron));
</script>

{#if state === 'done' || state === 'missed'}<State state={state === 'done' ? 'done' : 'warning'} label={t(state === 'done' ? 'ran' : 'over')} /><span class="block text-xs text-muted">{t('never')}</span>{/if}
