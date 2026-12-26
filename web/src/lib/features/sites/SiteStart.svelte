<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { allowed, session } from '#lib/session.svelte.ts';
  import CopyButton from '#lib/ui/CopyButton.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SecretOnce from '#lib/ui/SecretOnce.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { APPS, isApp } from './apps.ts';
  import DnsRecords from './DnsRecords.svelte';
  import { siteUrl, type Site } from './site.ts';
  import { started } from './started.svelte.ts';

  const t = messages('sites.start', {
    login: 'Sign in to {app}', wait: 'This works once the installation has finished.', ready: '{app} is installed.', address: 'Address', user: 'User name', copyUser: 'Copy the user name', password: 'Password of {user}', close: 'I have noted this', newTab: '(opens in a new tab)',
    plain: 'There is no certificate yet, so the password would travel unencrypted. Better wait for it.',
    away: 'Not pointing to this server yet: {names}.', noCertificate: 'There is no certificate yet.', follows: 'The certificate follows by itself: the server keeps trying.', next: 'Next try:', retry: 'Open certificates',
  });
  /** What is left to do after creating a site or installing an app. */
  let { site }: { site: Site } = $props();
  const start = $derived(started.get(site.id));
  const job = createQuery(() => ({ queryKey: keys.jobs.one(start?.job ?? 0), queryFn: () => ok(api.GET('/jobs/{id}', { params: { path: { id: start!.job } } })), enabled: Boolean(start?.login) }));
  const state = $derived(job.data?.job.state);
  const login = $derived(state === 'failed' || state === 'canceled' ? undefined : start?.login);
  const app = $derived(login && isApp(login.app) ? APPS[login.app] : undefined);
  const address = $derived((siteUrl(site) ?? '/') + (app?.login ?? ''));

  /** The certificate that has never worked; later failures are the business of alerts. */
  const failed = $derived(site.certificate?.state === 'failed' && !site.certificate.not_after ? site.certificate : undefined);
  const away = $derived(site.certificate?.not_after ? [] : (start?.away ?? []).map(({ domain }) => domain));
  /** Names of private networks and requests that were switched off have no next try, or one far away. */
  const retries = $derived(session.info?.auto_certificates !== false && (failed ? failed.renew_at * 1000 > Date.now() && failed.renew_at * 1000 < Date.now() + 3 * 86_400_000 : Boolean(site.certificate)));
  const names = $derived(away.length ? away : [...site.config.domains, ...site.config.redirect_domains].slice(0, 4));
</script>

{#if login && app}
  <Section title={t('login', { app: app.name })} text={state === 'done' ? t('ready', { app: app.name }) : t('wait')}>
    <div class="grid gap-3 p-4 text-[13px]">
      <dl class="grid grid-cols-[auto_1fr] items-center gap-x-6 gap-y-1">
        <dt class="text-muted">{t('address')}</dt>
        <dd class="min-w-0 break-all">{#if state === 'done'}<a class="link" href={address} target="_blank" rel="noreferrer">{address} <span class="sr-only">{t('newTab')}</span></a>{:else}{address}{/if}</dd>
        <dt class="text-muted">{t('user')}</dt>
        <dd class="flex min-w-0 items-center gap-1 font-mono"><span class="min-w-0 break-all">{login.user}</span><CopyButton value={login.user} label={t('copyUser')} /></dd>
      </dl>
      {#if login.password}<SecretOnce label={t('password', { user: login.user })} value={login.password} />{/if}
      {#if state === 'done' && address.startsWith('http:')}<p class="text-muted">{t('plain')}</p>{/if}
      <div><button type="button" class="btn btn-sm" onclick={() => started.set(site.id, { ...start!, login: undefined })}>{t('close')}</button></div>
    </div>
  </Section>
{/if}

{#if failed || away.length}
  <Notice type="warning">
    <div class="grid gap-2">
      <p><span class="font-medium">{away.length ? t('away', { names: away.join(', ') }) : t('noCertificate')}</span> {away.length ? '' : failed?.last_error}</p>
      <DnsRecords {names} />
      {#if retries}<p>{t('follows')} {#if failed}{t('next')} <Time at={failed.renew_at} />{/if}</p>{/if}
      {#if failed && allowed('requestCertificate')}<p><a class="link" href="/certificates?site={site.id}">{t('retry')}</a></p>{/if}
    </div>
  </Notice>
{/if}
