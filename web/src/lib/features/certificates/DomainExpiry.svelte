<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { date } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import Load from '#lib/ui/Load.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Switch from '#lib/ui/Switch.svelte';

  const t = messages('certificates.domains', {
    title: 'Domain registrations', toggle: 'Warn before expiry',
    help: 'Once a day per domain, the server asks IANA (data.iana.org) and then the registry of the domain over RDAP when the registration ends, so these two learn the domain and the address of the server.',
    none: 'The first answers arrive within a few hours.', unknown: 'Unknown', ends: 'Ends on {date}',
  });
  const query = createQuery(() => ({ queryKey: keys.domainExpiry, queryFn: () => ok(api.GET('/domain-expiry')) }));
  async function change(enabled: boolean) {
    await attempt(() => ok(api.PUT('/domain-expiry', { body: { enabled } })));
    await queryClient.invalidateQueries({ queryKey: keys.domainExpiry });
  }
</script>

<Load {query}>
  {#snippet children(expiry)}
    <Section title={t('title')} text={t('help')}>
      {#snippet actions()}<Switch label={t('toggle')} checked={expiry.enabled} onchange={change} />{/snippet}
      {#if expiry.enabled}
        {#if expiry.domains.length === 0}<p class="px-4 pb-3 text-[13px] text-muted">{t('none')}</p>{/if}
        <ul class="divide-y divide-border">
          {#each expiry.domains as item (item.domain)}
            <li class="flex flex-wrap justify-between gap-x-3 px-4 py-2 text-[13px]">
              <span class="min-w-0 font-medium break-all">{item.domain}</span>
              <span class="text-muted">{item.expires_at ? t('ends', { date: date(item.expires_at) }) : t('unknown')}</span>
            </li>
          {/each}
        </ul>
      {/if}
    </Section>
  {/snippet}
</Load>
