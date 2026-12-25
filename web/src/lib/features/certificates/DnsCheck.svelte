<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { isDomain } from '#lib/features/sites/draft.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { errorText } from '#lib/toast.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';

  const t = messages('certificates.dns', {
    check: 'Check DNS now', result: 'DNS check', here: 'Points to this server.', away: 'Does not point to this server.', addresses: 'Found: {addresses}', all: 'All domains point to this server.', some: 'One domain needs a change.|{count} domains need a change.', limit: 'Only the first {count} domains are checked.',
  });
  type Result = Pick<Schemas['DnsCheck'], 'domain' | 'addresses' | 'points_here' | 'message'>;
  /** Looks up where domains point to and says what to change. */
  let { domains }: { domains: string[] } = $props();
  const MAX = 10;
  const valid = $derived(domains.filter((domain) => isDomain(domain)).slice(0, MAX));
  let results = $state.raw<Result[]>([]);
  let busy = $state(false);
  /** Results of names that are no longer in the list are not shown. */
  const shown = $derived(results.filter(({ domain }) => domains.includes(domain)));
  const wrong = $derived(shown.filter((result) => !result.points_here).length);

  const look = (domain: string): Promise<Result> =>
    ok(api.GET('/dns-check', { params: { query: { domain } } })).then((result) => ({ ...result, domain }), (error) => ({ domain, addresses: [], points_here: false, message: errorText(error) ?? '' }));
  async function check() {
    busy = true;
    results = await Promise.all(valid.map(look));
    busy = false;
  }
</script>

<div class="grid gap-2">
  <div><button type="button" class="btn btn-sm" disabled={busy || !valid.length} onclick={check}><Icon name={busy ? 'loader' : 'network'} class={busy ? 'spin' : ''} />{t('check')}</button></div>
  <p class="sr-only" role="status">{shown.length && !busy ? (wrong ? t('some', { count: wrong }) : t('all')) : ''}</p>
  {#if shown.length}
    <ul class="divide-y divide-border rounded-md border border-border" aria-label={t('result')}>
      {#each shown as { domain, points_here: here, message, addresses } (domain)}
        <li class="flex items-start gap-2 px-3 py-2 text-[13px]">
          <Icon name={here ? 'circle-check' : 'triangle-alert'} class="mt-0.5 {here ? 'text-success' : 'text-warning'}" />
          <div class="min-w-0">
            <p class="font-medium break-all">{domain}</p>
            <p class="text-muted">{here ? t('here') : message || t('away')}</p>
            {#if !here && addresses.length}<p class="font-mono text-xs break-all text-muted">{t('addresses', { addresses: addresses.join(', ') })}</p>{/if}
          </div>
        </li>
      {/each}
    </ul>
    {#if domains.length > MAX}<p class="help">{t('limit', { count: MAX })}</p>{/if}
  {/if}
</div>
