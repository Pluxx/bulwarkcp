<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { isOver, jobsPanel } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import Notice from '#lib/ui/Notice.svelte';
  import { allowed } from '#lib/session.svelte.ts';
  import { panelUrl } from './access.ts';
  import { entranceOptions } from './queries.ts';

  const t = messages('settings.address', {
    named: 'The certificate and the web server are being set up. Until that is done, use the address you have open now. Then the panel opens at', local: 'The panel is being closed for the internet. Then the only way in is the SSH tunnel described below, at',
    namedDone: 'The panel now opens at', localDone: 'The panel is closed for the internet. Open the SSH tunnel described below, then go to', failed: 'The new address could not be set up, so the panel stays where it was. The log says why; save again to repeat it.', log: 'Show log',
  });
  /** Where the panel can be reached after the job that changes its address. */
  let { job, hostname }: { job: number; hostname: string } = $props();
  const query = createQuery(() => ({ queryKey: keys.jobs.one(job), queryFn: () => ok(api.GET('/jobs/{id}', { params: { path: { id: job } } })) }));
  // The connection may end with the old address; then the last known state stays.
  const state = $derived(query.data?.job.state ?? 'queued');
  const entrance = createQuery(() => ({ ...entranceOptions(), enabled: allowed('getEntrance') }));
  /** A new name needs the secret address once more. It is the same behind every name. */
  const secret = $derived(entrance.data?.path ?? '');
  const address = $derived(hostname ? panelUrl(hostname) + secret : 'http://localhost:8443');
</script>

<div role="status">
  {#if isOver(state) && state !== 'done'}
    <Notice type="warning">{t('failed')} <button type="button" class="link" onclick={() => jobsPanel.show(job)}>{t('log')}</button></Notice>
  {:else}
    <Notice type={state === 'done' ? 'success' : 'info'}>{t(`${hostname ? 'named' : 'local'}${state === 'done' ? 'Done' : ''}`)} <a class="link font-medium break-all" href={address}>{address}</a>.</Notice>
  {/if}
</div>
