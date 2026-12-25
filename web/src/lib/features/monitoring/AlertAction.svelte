<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import type { Alert } from './alerts.ts';

  const t = messages('monitoring.alertAction', { renew: 'Renew now', retry: 'Try again' });
  /** The button for alerts that one job solves; for all others there is none, only their page. */
  let { alert }: { alert: Alert } = $props();
  const place = $derived(alert.page?.split('?')[0]);
  const site = createQuery(() => ({
    queryKey: keys.sites.one(alert.site_id!), queryFn: () => ok(api.GET('/sites/{site_id}', { params: { path: { site_id: alert.site_id! } } })),
    enabled: place === '/certificates' && Boolean(alert.site_id) && allowed('renewCertificate'),
  }));
  const certificate = $derived(site.data?.certificate);
  let busy = $state(false);

  async function act(work: () => Promise<unknown>) {
    busy = true;
    await attempt(work);
    busy = false;
  }
  const renew = (id: number) => act(() => startJob(ok(api.POST('/certificates/{id}/renew', { params: { path: { id } } }))));
</script>

{#if certificate?.kind === 'acme' && certificate.state !== 'pending'}
  {const label = $derived(certificate.state === 'failed' ? t('retry') : t('renew'))}
  <button type="button" class="btn btn-sm" aria-label="{label}: {certificate.name}" disabled={busy} onclick={() => renew(certificate.id)}>{label}</button>
{/if}
