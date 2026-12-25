<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { allowed, feature } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import State from '#lib/ui/State.svelte';
  import CopyDialog from './CopyDialog.svelte';
  import PushDialog from './PushDialog.svelte';
  import { sitesOptions } from './queries.ts';
  import { mainDomain, openSite } from './site.ts';

  const t = messages('sites.copies', {
    staging: 'Staging copies', stagingText: 'Try changes on a copy, then bring its files to the live site', newStaging: 'Create staging copy', none: 'No staging copy yet', noneText: 'It gets its own domain, files and databases. Search engines are asked to stay away. The live site is not touched.',
    clone: 'Independent copy', cloneText: 'A new site with the same files and settings, for example as a starting point for another project. Scheduled commands and SFTP keys are not copied. It has no link to this one.', newClone: 'Copy as a new site',
    isStaging: 'This is a staging copy', isStagingText: 'Try out changes here. When you are happy, bring the files to the live site.', live: 'Live site', push: 'Bring to live site', pushTitle: 'Bring to the live site', noLive: 'The live site is in the trash or was deleted, so there is nothing to push to.',
    nested: 'A staging copy cannot have a staging copy of its own.', open: 'Open', certificate: 'Get a certificate',
  });
  const open = openSite();
  const site = $derived(open());
  const sites = createQuery(() => sitesOptions());
  const databases = createQuery(() => ({ queryKey: keys.databases.list({ site: site.id }), queryFn: () => ok(api.GET('/databases', { params: { query: { site_id: site.id } } })), enabled: feature('databases') }));
  const live = $derived(sites.data?.find(({ id }) => id === site.parent_id));
  let dialog = $state<'staging' | 'clone' | 'push'>();
</script>

{#if site.parent_id}
  <Section title={t('isStaging')} text={t('isStagingText')}>
    <Load query={sites} rows={2}>
      {#snippet children()}
        {#if live}
          <div class="flex flex-wrap items-center gap-3 px-4 py-3 text-[13px]">
            <p class="min-w-0 flex-1 basis-52"><span class="block text-xs text-muted">{t('live')}</span><a class="link font-medium break-all" href="/sites/{live.id}">{live.domain}</a></p>
            <button type="button" class="btn btn-primary" onclick={() => (dialog = 'push')}><Icon name="upload" />{t('push')}</button>
          </div>
        {:else}<div class="p-4"><Notice type="warning">{t('noLive')}</Notice></div>{/if}
      {/snippet}
    </Load>
  </Section>
{:else}
  <Section title={t('staging')} text={t('stagingText')}>
    {#snippet actions()}<button type="button" class="btn btn-sm btn-primary" disabled={!sites.data || databases.isLoading} onclick={() => (dialog = 'staging')}><Icon name="plus" />{t('newStaging')}</button>{/snippet}
    <Load query={sites} rows={2}>
      {#snippet children(list)}
        {const copies = $derived(list.filter(({ parent_id }) => parent_id === site.id))}
        {#if copies.length === 0}<EmptyState icon="copy" title={t('none')} text={t('noneText')} />{/if}
        <ul class="divide-y divide-border">
          {#each copies as copy (copy.id)}
            <li class="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-2 text-[13px]"><a class="link min-w-0 flex-1 font-medium break-all" href="/sites/{copy.id}">{copy.domain}</a><State state={copy.state} />{#if copy.tls === 'none' && copy.state === 'active' && allowed('requestCertificate')}<a class="btn btn-sm" href="/certificates?request={copy.id}" aria-label="{t('certificate')}: {copy.domain}">{t('certificate')}</a>{/if}<a class="btn btn-ghost btn-sm" href="/sites/{copy.id}/copies" aria-label="{t('open')}: {copy.domain}">{t('open')}</a></li>
          {/each}
        </ul>
      {/snippet}
    </Load>
  </Section>
{/if}
<Section title={t('clone')} text={t('cloneText')}>
  <div class="flex flex-wrap items-center gap-3 px-4 py-3"><button type="button" class="btn" disabled={!sites.data || databases.isLoading} onclick={() => (dialog = 'clone')}><Icon name="copy" />{t('newClone')}</button>{#if site.parent_id}<p class="text-xs text-muted">{t('nested')}</p>{/if}</div>
</Section>

{#if dialog === 'push' && live}<PushDialog {site} {live} onclose={() => (dialog = undefined)} />
{:else if dialog === 'staging' || dialog === 'clone'}
  <CopyDialog id={site.id} domain={mainDomain(site)} staging={dialog === 'staging'} taken={sites.data?.map(({ name }) => name) ?? []} databases={databases.data?.map(({ name }) => name)} onclose={() => (dialog = undefined)} />
{/if}
