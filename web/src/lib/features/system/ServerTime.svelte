<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { Draft } from '#lib/draft.svelte.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import State from '#lib/ui/State.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import ZoneField from '#lib/ui/ZoneField.svelte';
  import { dateTimeIn, isZone } from '#lib/zones.ts';

  const t = messages('system.time', {
    title: 'Time', server: 'Time of the server', clock: 'Clock', synced: 'Set over the network', host: 'Set by the host', hostText: 'This server is a container and uses the clock of its host.', syncedBy: 'By {service}', waiting: 'Not set yet', waitingBy: '{service} runs but has not reached a time server yet.', off: 'Nothing sets the clock', offText: 'A clock that is wrong breaks certificates and sign-in codes.', sync: 'Set the clock over the network', synchronized: 'The clock is now set over the network',
    zone: 'Time zone', zoneHelp: 'Type a city, such as Berlin. The panel and its schedules follow this zone at once, programs and databases of the sites after their next restart.', there: 'There it is {time}.', unknown: 'Choose a time zone from the list.', save: 'Save time zone', saved: 'Time zone saved',
  });
  const query = createQuery(() => ({ queryKey: keys.system.time, queryFn: () => ok(api.GET('/system/time')) }));
  const draft = new Draft({ zone: '' });
  $effect.pre(() => {
    if (query.data) draft.follow({ zone: query.data.zone });
  });
  const chosen = $derived(draft.value.zone.trim());
  const there = $derived(draft.dirty && query.data && isZone(chosen) ? dateTimeIn(query.data.now, chosen) : undefined);

  async function save(zone: string, sync: boolean) {
    const fresh = await ok(api.PUT('/system/time', { body: { zone, sync } }));
    queryClient.setQueryData(keys.system.time, fresh);
  }
  /** A container has the clock of its host, which reports itself as the service. */
  const clockOf = ({ service, synced }: Schemas['ServerTime']) =>
    service === 'host' ? { state: 'ok', label: t('host'), text: t('hostText') }
    : synced ? { state: 'ok', label: t('synced'), text: service && t('syncedBy', { service }) }
    : service ? { state: 'pending', label: t('waiting'), text: t('waitingBy', { service }) }
    : { state: 'warning', label: t('off'), text: t('offText') };
  const form = new Form(async () => {
    const zone = chosen;
    if (!form.check({ zone: !isZone(zone) && t('unknown') })) return;
    await save(zone, false);
    draft.value.zone = zone;
    draft.saved({ zone });
    toast(t('saved'), { type: 'success' });
  }, ['zone']);
  let syncing = $state(false);
  async function sync() {
    syncing = true;
    if (await attempt(() => save('', true))) toast(t('synchronized'), { type: 'success' });
    syncing = false;
  }
</script>

<Section title={t('title')}>
  <Load {query} rows={4}>
    {#snippet children(time)}
      <dl class="grid gap-x-4 gap-y-3 px-4 pb-4 sm:grid-cols-2">
        <div><dt class="text-xs text-muted">{t('server')}</dt><dd class="text-[13px] font-medium">{isZone(time.zone) ? dateTimeIn(time.now, time.zone) : time.zone}</dd></div>
        <div>
          <dt class="text-xs text-muted">{t('clock')}</dt>
          <dd class="text-[13px]">
            <State state={clockOf(time).state} label={clockOf(time).label} />
            <p class="text-xs text-muted">{clockOf(time).text}</p>
            {#if !time.service && !time.synced && allowed('setTime')}<button type="button" class="btn btn-sm mt-2" aria-busy={syncing} disabled={syncing} onclick={() => sync()}>{t('sync')}</button>{/if}
          </dd>
        </div>
      </dl>
      {#if allowed('setTime')}
        <form class="grid gap-3 border-t border-border p-4" novalidate onsubmit={form.submit}>
          {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
          <ZoneField label={t('zone')} bind:value={draft.value.zone} help={there ? t('there', { time: there }) : t('zoneHelp')} class="max-w-sm" required error={form.field('zone')} />
          <div><SubmitButton label={t('save')} busy={form.busy} /></div>
        </form>
      {/if}
    {/snippet}
  </Load>
</Section>
