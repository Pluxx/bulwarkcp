<script lang="ts">
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import State from '#lib/ui/State.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { unixTime } from './schedule.ts';

  const t = messages('sites.cronResult', { never: 'Never', exit: 'ended with code {code}', ok: 'succeeded', failed: 'failed', running: 'running' });
  /** When a scheduled command ran last, and how that ended. */
  let { cron }: { cron: Schemas['CronJob'] } = $props();
  const at = $derived(unixTime(cron.last_run));
</script>

{#if !at}<span class="text-subtle">{t('never')}</span>
{:else}
  <Time {at} />
  {#if cron.result}<span class="block"><State state={cron.result === 'success' ? 'done' : cron.result === 'running' ? 'running' : 'failed'} label={cron.result === 'success' ? t('ok') : cron.result === 'running' ? t('running') : cron.exit_code ? t('exit', { code: cron.exit_code }) : t('failed')} /></span>{/if}
{/if}
