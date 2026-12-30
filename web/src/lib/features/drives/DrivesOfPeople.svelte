<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { maskEmails } from '#lib/mask.ts';
  import Email from '#lib/ui/Email.svelte';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { disconnect } from './disconnect.ts';
  import { serviceOf } from './drives.ts';

  type Row = Schemas['DriveOfPerson'];
  const t = messages('drives.people', { title: 'Connected cloud drives', text: 'You see who connected one, but neither its name nor its files.', used: 'Last used:', remove: 'Disconnect', removeOf: 'Disconnect {service} of {email}' });
  const query = createQuery(() => ({ queryKey: keys.drives.people, queryFn: () => ok(api.GET('/drives/all')) }));
  const emailOf = (row: Row) => maskEmails(row.email);
</script>

<!-- Nothing connected needs no section. -->
{#if query.data?.length || query.isError}
  <Section title={t('title')} text={t('text')}>
    {#if query.data}
      <ul class="divide-y divide-border border-t border-border">
        {#each query.data as row (row.id)}
          <li class="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-2">
            <span class="min-w-0 flex-1 basis-48">
              <span class="block font-medium"><Email email={row.email} /></span>
              <span class="block text-xs text-muted">{serviceOf(row.kind)} · {t('used')} <Time at={row.used_at} /></span>
            </span>
            <button type="button" class="btn btn-sm" aria-label={t('removeOf', { service: serviceOf(row.kind), email: emailOf(row) })} onclick={() => void disconnect(row, { email: emailOf(row) })}>{t('remove')}</button>
          </li>
        {/each}
      </ul>
    {:else}<ErrorState error={query.error} retry={() => query.refetch()} />{/if}
  </Section>
{/if}
