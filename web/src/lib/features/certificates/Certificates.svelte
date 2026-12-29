<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { sitesOptions } from '#lib/features/sites/queries.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import { certificatesOptions } from './certificate.ts';
  import CertificateTable from './CertificateTable.svelte';
  import RequestCertificate from './RequestCertificate.svelte';
  import UploadCertificate from './UploadCertificate.svelte';
  import DomainExpiry from './DomainExpiry.svelte';

  const t = messages('certificates.list', { request: 'Request certificate', upload: 'Upload', only: 'Certificates of {site}.', all: 'Show all', none: 'No certificates yet', noneText: 'Let’s Encrypt issues them for free, and the panel renews them by itself.', noneViewer: 'Certificates of your sites appear here.' });
  const query = createQuery(() => certificatesOptions());
  /** "?site=3" shows the certificates of that site, "?request=3" asks for one. */
  const wanted = $derived(allowed('requestCertificate') ? Number(page.url.searchParams.get('request')) || undefined : undefined);
  const siteId = $derived(Number(page.url.searchParams.get('site')));
  const sites = createQuery(() => ({ ...sitesOptions(), enabled: siteId > 0 }));
  const site = $derived(sites.data?.find(({ id }) => id === siteId)?.domain);
  let requesting = $state(false);
  function close() {
    requesting = false;
    if (wanted) void goto('/certificates', { replace: true, reset: false });
  }
  /** Name to upload under; empty for a new one. */
  let upload = $state<string>();
</script>

<Load {query}>
  {#snippet children(certificates)}
    {#if allowed('requestCertificate')}
      <div class="flex flex-wrap justify-end gap-2">
        {#if allowed('uploadCertificate')}<button type="button" class="btn btn-sm" onclick={() => (upload = '')}><Icon name="upload" />{t('upload')}</button>{/if}
        <button type="button" class="btn btn-sm btn-primary" onclick={() => (requesting = true)}><Icon name="plus" />{t('request')}</button>
      </div>
    {/if}
    {const own = $derived(site ? certificates.filter(({ domains }) => domains.includes(site)) : [])}
    {#if own.length}<p class="text-[13px] text-muted">{t('only', { site: site! })} <a class="link" href="/certificates">{t('all')}</a></p>{/if}
    <CertificateTable certificates={own.length ? own : certificates} onreplace={(name) => (upload = name)}>
      {#snippet empty()}<EmptyState icon="certificate" title={t('none')} text={allowed('requestCertificate') ? t('noneText') : t('noneViewer')} />{/snippet}
    </CertificateTable>
  {/snippet}
</Load>
{#if allowed('getDomainExpiry')}<DomainExpiry />{/if}
{#if requesting || wanted}<RequestCertificate site={wanted} onclose={close} />{/if}
{#if upload !== undefined}<UploadCertificate name={upload} onclose={() => (upload = undefined)} />{/if}
