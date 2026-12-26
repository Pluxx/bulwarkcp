<script lang="ts">
  import type { Snippet } from 'svelte';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { date } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { sitesOptions } from '#lib/features/sites/queries.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Menu, { type MenuItem } from '#lib/ui/Menu.svelte';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import { expiryOf, type Certificate } from './certificate.ts';
  import { offLabel, switchOffHttps } from './https.ts';

  const t = messages('certificates.table', {
    label: 'Certificates', filter: 'Filter certificates', domains: 'Domains', state: 'State', expires: 'Expires', issuer: 'Issued by', sites: 'Used by', unused: 'Not used', actions: 'Actions', more: 'Actions for {name}', moreDomains: 'and one more|and {count} more',
    today: 'Today', left: 'In one day|In {count} days', ago: 'One day ago|{count} days ago', never: 'Not issued yet', renews: 'Renews by itself from {date}', own: 'Uploaded: does not renew by itself', idle: 'Not used, will not be renewed', renewFailed: 'Renewal failed', uploaded: 'Uploaded',
    renew: 'Renew now', retry: 'Try again', replace: 'Upload the next one', remove: 'Delete',
    removeTitle: 'Delete the certificate {name}?', removeBody: 'Its key is deleted too. No site uses it.', removeAction: 'Delete certificate', inUse: '{name} is in use', inUseText: 'Give these sites another certificate first: {sites}.',
  });
  let { certificates, empty, onreplace }: { certificates: Certificate[]; empty: Snippet; onreplace: (name: string) => void } = $props();

  function words(certificate: Certificate): string {
    const { state, days } = expiryOf(certificate);
    if (!certificate.not_after) return t('never');
    if (state === 'expired') return t('ago', { count: -days });
    return days === 0 ? t('today') : t('left', { count: days });
  }
  const renew = ({ id }: Certificate) => attempt(() => startJob(ok(api.POST('/certificates/{id}/renew', { params: { path: { id } } }))));
  async function remove({ id, name, sites }: Certificate) {
    if (sites.length) return toast(t('inUse', { name }), { type: 'warning', detail: t('inUseText', { sites: sites.join(', ') }) });
    if (!(await confirmAction({ title: t('removeTitle', { name }), body: t('removeBody'), action: t('removeAction'), danger: true }))) return;
    await attempt(() => startJob(ok(api.DELETE('/certificates/{id}', { params: { path: { id } } }))));
  }
  /** Certificates name their sites, the server wants the number. */
  async function switchOff(certificate: Certificate) {
    await attempt(async () => {
      const site = (await queryClient.fetchQuery(sitesOptions())).find(({ name }) => name === certificate.sites[0]);
      if (site) await switchOffHttps(site, certificate);
    });
  }
  function menu(certificate: Certificate): MenuItem[] {
    const { kind, state, name } = certificate;
    return [
      ...(kind === 'acme' && state !== 'pending' && allowed('renewCertificate') ? [{ label: state === 'failed' ? t('retry') : t('renew'), icon: 'refresh' as const, run: () => void renew(certificate) }] : []),
      ...(kind === 'custom' && allowed('uploadCertificate') ? [{ label: t('replace'), icon: 'upload' as const, run: () => onreplace(name) }] : []),
      ...(certificate.sites.length === 1 && state !== 'pending' && allowed('removeSiteCertificate') ? [{ label: offLabel(certificate), icon: 'x' as const, separated: true, run: () => void switchOff(certificate) }] : []),
      ...(allowed('deleteCertificate') ? [{ label: t('remove'), icon: 'trash' as const, danger: true, separated: true, run: () => void remove(certificate) }] : []),
    ];
  }
  const columns = $derived<Column<Certificate>[]>([
    { key: 'domains', label: t('domains'), value: (c) => c.domains.join(' '), cell: domains },
    { key: 'state', label: t('state'), value: (c) => expiryOf(c).state, cell: state, from: 'sm' },
    { key: 'expires', label: t('expires'), value: (c) => c.not_after, cell: expires },
    { key: 'sites', label: t('sites'), value: (c) => c.sites.join(', ') || t('unused'), from: 'md' },
    { key: 'issuer', label: t('issuer'), value: (c) => (c.kind === 'custom' ? c.issuer || t('uploaded') : c.issuer), from: 'xl' },
    ...(allowed('renewCertificate') ? [{ key: 'actions', label: t('actions'), quiet: true, num: true, cell: actions }] : []),
  ]);
</script>

{#snippet domains(certificate: Certificate)}
  <span class="block font-medium break-all">{certificate.domains[0] ?? certificate.name}</span>
  {#if certificate.domains.length > 1}<span class="block text-xs break-all text-muted">{certificate.domains.slice(1, 3).join(', ')}{#if certificate.domains.length > 3}{' '}{t('moreDomains', { count: certificate.domains.length - 3 })}{/if}</span>{/if}
  {#if certificate.last_error}<span class="mt-1 flex max-w-prose items-start gap-1 text-xs text-danger"><Icon name="circle-alert" class="mt-px size-3.5" />{certificate.last_error}</span>{/if}
{/snippet}
{#snippet state(certificate: Certificate)}
  {const now = $derived(expiryOf(certificate).state)}
  <State state={certificate.state === 'failed' ? 'failed' : now} label={certificate.state === 'failed' && certificate.not_after ? t('renewFailed') : undefined} />
{/snippet}
{#snippet expires(certificate: Certificate)}
  {const now = $derived(expiryOf(certificate).state)}
  <span class="block whitespace-nowrap {now === 'expired' ? 'font-semibold text-danger' : now === 'expiring' ? 'font-semibold text-warning' : ''}">{words(certificate)}</span>
  {#if certificate.not_after}
    <span class="block text-xs text-muted">{date(certificate.not_after)}</span>
    {#if certificate.kind === 'acme' && certificate.unused}<span class="block text-xs text-muted">{t('idle')}</span>
    {:else}<span class="block text-xs text-muted max-lg:hidden">{certificate.kind === 'custom' ? t('own') : certificate.state === 'valid' && certificate.renew_at ? t('renews', { date: date(certificate.renew_at) }) : ''}</span>{/if}
  {/if}
{/snippet}
{#snippet actions(certificate: Certificate)}{#if menu(certificate).length}<Menu label={t('more', { name: certificate.name })} items={menu(certificate)} />{/if}{/snippet}

<Table label={t('label')} rows={certificates} {columns} key={(c) => c.id} filter={certificates.length > 8 ? t('filter') : undefined} sort={{ key: 'expires', down: false }} {empty} />
