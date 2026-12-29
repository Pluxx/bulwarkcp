<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { dateTime } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Notice from '#lib/ui/Notice.svelte';
  import { muteOptions } from './mute.ts';

  const t = messages('monitoring.muteNotice', {
    all: 'Alerts are muted until {until}. They still show here, and no messages go out, except for critical security alerts.',
    site: 'Alerts of this site are muted until {until}. They still show in the panel, and no messages go out, except for critical security alerts.',
    sites: 'Alerts of one site are muted.|Alerts of {count} sites are muted.',
  });
  /** With a site: whether its messages are held back. */
  let { siteId }: { siteId?: number } = $props();
  const mutes = createQuery(() => ({ ...muteOptions(), enabled: allowed('getAlertMutes') }));
  const own = $derived(mutes.data?.sites.find(({ site_id }) => site_id === siteId)?.until ?? 0);
  const until = $derived(Math.max(own, mutes.data?.until ?? 0));
</script>

{#if until}<Notice type="warning">{t(own > (mutes.data?.until ?? 0) ? 'site' : 'all', { until: dateTime(until) })}</Notice>
{:else if siteId === undefined && mutes.data?.sites.length}<Notice>{t('sites', { count: mutes.data.sites.length })}</Notice>{/if}
