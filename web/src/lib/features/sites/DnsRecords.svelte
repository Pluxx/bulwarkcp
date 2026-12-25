<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { messages } from '#lib/i18n/index.ts';
  import { can } from '#lib/session.svelte.ts';
  import CopyButton from '#lib/ui/CopyButton.svelte';
  import { systemOptions } from '../databases/queries.ts';

  const t = messages('sites.dnsRecords', {
    text: 'Create this where you manage the domain:', label: 'DNS records', copy: 'Copy {address}', unknown: 'Create an A record for {names} with the public address of this server, where you manage the domain.', enter: 'Tell the panel this address',
  });
  /** The records that lead a domain to this server. */
  let { names }: { names: string[] } = $props();
  const system = createQuery(() => systemOptions());
  const addresses = $derived(system.data?.addresses ?? []);
  const records = $derived(names.flatMap((name) => addresses.map((address) => ({ type: address.includes(':') ? 'AAAA' : 'A', name, address }))));
</script>

{#if records.length}
  <div class="text-[13px]">
    <p class="text-muted">{t('text')}</p>
    <ul class="mt-1.5 divide-y divide-border rounded-md border border-border" aria-label={t('label')}>
      {#each records as { type, name, address } (name + address)}
        <li class="flex items-center gap-x-3 py-0.5 ps-3 pe-1 font-mono text-xs">
          <span class="w-9 shrink-0 font-semibold">{type}</span>
          <span class="flex min-w-0 flex-1 flex-wrap gap-x-4"><span class="min-w-0 break-all sm:flex-1">{name}</span><span class="min-w-0 break-all sm:flex-1">{address}</span></span>
          <CopyButton value={address} label={t('copy', { address })} />
        </li>
      {/each}
    </ul>
  </div>
{:else if !system.isLoading}
  <p class="text-[13px] text-muted">{t('unknown', { names: names.join(', ') })} {#if system.data && can('admin')}<a class="link" href="/settings">{t('enter')}</a>{/if}</p>
{/if}
