<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Menu, { type MenuItem } from '#lib/ui/Menu.svelte';
  import { muteOptions, setMute } from './mute.ts';

  const t = messages('monitoring.mute', { mute: 'Mute alerts', muteSite: 'Mute site alerts', hour: 'For 1 hour', hours: 'For 8 hours', day: 'For 24 hours', end: 'End the mute' });
  /** Without a site it mutes all alerts. */
  let { siteId }: { siteId?: number } = $props();
  const may = $derived(allowed(siteId === undefined ? 'setAlertMute' : 'setSiteAlertMute'));
  const mutes = createQuery(() => ({ ...muteOptions(), enabled: may }));
  const muted = $derived(siteId === undefined ? !!mutes.data?.until : !!mutes.data?.sites.some(({ site_id }) => site_id === siteId));
  const items = $derived<MenuItem[]>([
    ...([[1, t('hour')], [8, t('hours')], [24, t('day')]] as const).map(([hours, label]) => ({ label, run: () => void setMute(hours, siteId) })),
    ...(muted ? [{ label: t('end'), separated: true, run: () => void setMute(0, siteId) }] : []),
  ]);
</script>

{#if may}
  <Menu label={siteId === undefined ? t('mute') : t('muteSite')} {items} class="btn btn-sm max-sm:min-w-[44px]">
    {#snippet trigger()}<Icon name="clock" />{#if siteId === undefined}{t('mute')}{:else}<span class="max-sm:sr-only">{t('muteSite')}</span>{/if}{/snippet}
  </Menu>
{/if}
