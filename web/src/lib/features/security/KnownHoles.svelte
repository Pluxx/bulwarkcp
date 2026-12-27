<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { jobOver, startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Switch from '#lib/ui/Switch.svelte';
  import HoleList from './HoleList.svelte';

  const t = messages('security.holes', {
    title: 'Known holes in PHP packages', about: 'Once a day, the panel compares the packages of TYPO3, Symfony, Drupal and other Composer projects with the public list of security holes.',
    sends: 'For this, packagist.org gets the names of the packages that come from there, and the address of this server. It gets no names of sites, versions or private packages.',
    toggle: 'Look for known holes once a day', check: 'Check now', none: 'No Composer project has been found yet.', private: 'No package comes from packagist.org, so none could be checked.', fine: 'No known holes in {count} packages.', package: 'Package',
    close: 'To close them, install the updates on the page of the site, under Packages. For a site that comes from Git, update the packages in its repository.',
  });

  const query = createQuery(() => ({ queryKey: keys.holes, queryFn: () => ok(api.GET('/security/holes')) }));
  const refresh = () => queryClient.invalidateQueries({ queryKey: keys.security });
  let busy = $state(false);
  async function run(action: () => Promise<unknown>) {
    busy = true;
    await attempt(async () => { await action(); await refresh(); });
    busy = false;
  }
  const toggle = (enabled: boolean) => run(() => ok(api.PUT('/security/holes', { body: { enabled } })));
  const check = () => run(async () => jobOver(await startJob(ok(api.POST('/security/holes')))));
</script>

<div id="holes" class="scroll-mt-20">
<Load {query} rows={3}>
  {#snippet children({ enabled, sites })}
    <Section title={t('title')}>
      {#snippet actions()}
        {#if enabled && allowed('checkKnownHoles')}<button type="button" class="btn btn-sm" disabled={busy} onclick={check}><Icon name={busy ? 'loader' : 'refresh'} class={busy ? 'spin' : ''} />{t('check')}</button>{/if}
        {#if allowed('setKnownHoles')}<Switch label={t('toggle')} checked={enabled} disabled={busy} onchange={toggle} />{/if}
      {/snippet}
      <div class="grid gap-4 p-4">
        <div class="grid max-w-2xl gap-2 text-[13px] text-muted"><p>{t('about')}</p><p>{t('sends')}</p></div>
        {#if enabled && !sites.length}<p class="text-[13px]">{t('none')}</p>{/if}
        {#if sites.some(({ holes }) => holes.length)}<p class="max-w-2xl text-[13px]">{t('close')}</p>{/if}
        <HoleList title={t('title')} {sites} subject={t('package')} fine={(count) => t('fine', { count })} unchecked={t('private')} />
      </div>
    </Section>
  {/snippet}
</Load>
</div>
