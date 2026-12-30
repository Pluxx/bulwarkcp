<script lang="ts">
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { changes, Draft } from '#lib/draft.svelte.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { LANGUAGES } from '#lib/i18n/languages.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubTabs from '#lib/ui/SubTabs.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextArea from '#lib/ui/TextArea.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { splitNetworks } from './access.ts';
  import { saveSettings, type Settings } from './queries.ts';

  const t = messages('settings.general', {
    security: 'Security', updates: 'Automatic security updates', updatesHelp: 'Within about 30 minutes: security updates of the system, and all updates of PHP, Docker and CrowdSec. Sites keep their PHP version, such as 8.4, and restart briefly. You get a message about each PHP update. Other updates wait under System, Updates. Ubuntu’s own automatic updates work independently of this.',
    wayBack: 'Undo faulty PHP updates', wayBackHelp: 'For an hour after a PHP update, the panel watches the logs of the sites. If PHP crashes, doesn’t start or keeps reporting a new fatal error, the old version comes back. Security holes that the update closed are then open again. Not for sites with FrankenPHP.',
    backUp: 'Back up before changes', backUpHelp: 'Deploys, rollbacks and pushes of a staging site then save a backup of the site first, and stop if it fails. They take longer. Sites without backups change as before. Updates of WordPress and Composer always save one.',
    restart: 'Restart the server for updates', restartHelp: 'Only when an update needs it, such as a new kernel. All sites are offline for a minute or two. Running backups, restores and updates finish first. The time is that of the server.', never: 'Never on its own', between: '{from} to {to}',
    protocols: 'Protocols of the web server', protocolsHelp: 'Switch one off only while it has a security hole without an update, or for a test. Browsers then use the next older one: sites keep working, but load a little slower. Saving restarts the web server.', http2: 'HTTP/2', http3: 'HTTP/3', http3Help: 'The web server of Debian 13 has it, that of Ubuntu 24.04 doesn’t.',
    memory: 'Memory', saveMemory: 'Save memory', saveMemoryHelp: 'Saves about 40 MB, mostly in MariaDB. Large, busy databases can be slightly slower. Running programs follow after their next restart.',
    factor: 'Require a second factor', factorHelp: 'Everyone signs in with a passkey or an authenticator app in addition to the password.',
    signIn: 'Alerts for new browsers', signInHelp: 'You get an alert when somebody signs in with a browser that the panel does not know yet.',
    offTitle: 'Stop requiring a second factor?', offBody: 'A stolen password alone then opens this panel, and with it the whole server.', offAction: 'Stop requiring it',
    certificates: 'Certificates', email: 'Contact for certificates', emailHelp: 'Optional. The certificate authority writes here about problems with your certificates.', badEmail: 'Enter a plain email address, or nothing.',
    auto: 'Automatic certificates', autoHelp: 'A request that fails is repeated once a day for a month. When this is off, new sites use plain HTTP until you request a certificate or upload your own. Certificates that work are still renewed.',
    staging: 'Use the test environment', stagingHelp: 'For trying things out only: browsers don’t trust these certificates.',
    addresses: 'Public addresses of this server', addressesHelp: 'Only needed behind a router or a cloud network. Domains have to point here. One address per line; empty uses the server’s own.',
    languages: 'Languages', languagesText: 'English is always there. Each person chooses one of the others in the menu at the top.', languagesHelp: 'A browser loads only the language it shows.', report: 'Report', often: 'Send a summary', reportHelp: 'It goes to your notification channels.', off: 'Never', daily: 'Every day', weekly: 'Every week', channels: 'Notification channels',
    save: 'Save settings', saved: 'Settings saved', tabs: 'Parts of the settings', onlyOwner: 'Only an owner can change the settings.',
  });
  let { settings }: { settings: Settings } = $props();
  const inputOf = (settings: Settings) => ({ require_2fa: settings.require_2fa, auto_security_updates: settings.auto_security_updates, php_way_back: settings.php_way_back ?? true, back_up_first: settings.back_up_first ?? false, auto_restart_hour: settings.auto_restart_hour ?? -1, auto_certificates: settings.auto_certificates ?? true, http2: settings.http2 ?? true, http3: settings.http3 ?? true, save_memory: settings.save_memory, languages: [...(settings.languages ?? [])], sign_in_alerts: settings.sign_in_alerts ?? true, acme_email: settings.acme_email, acme_staging: settings.acme_staging, report: settings.report, addresses: (settings.server_ips ?? []).join('\n') });
  // svelte-ignore state_referenced_locally
  const draft = new Draft(inputOf(settings));
  const input = $derived(draft.value);
  $effect.pre(() => draft.follow(inputOf(settings)));
  let tab = $state<'security' | 'certificates' | 'report' | 'languages'>();
  const PACKS = Object.entries(LANGUAGES).filter(([code]) => code !== 'en');
  const disabled = !allowed('updateSettings');
  const clock = (hour: number) => `${String(hour % 24).padStart(2, '0')}:00`;
  const hours = [{ value: -1, label: t('never') }, ...Array.from({ length: 24 }, (_, hour) => ({ value: hour, label: t('between', { from: clock(hour), to: clock(hour + 1) }) }))];

  const settingsOf = ({ addresses, ...rest }: ReturnType<typeof inputOf>) => ({ ...rest, acme_email: rest.acme_email.trim(), server_ips: splitNetworks(addresses) });
  const form = new Form(async () => {
    const sent = $state.snapshot(input);
    const [before, next] = [settingsOf(draft.base), settingsOf(sent)];
    if (!form.check({ acme_email: next.acme_email !== '' && !/^\S+@\S+$/.test(next.acme_email) && t('badEmail') })) return;
    if (before.require_2fa && !next.require_2fa && !(await confirmAction({ title: t('offTitle'), body: t('offBody'), action: t('offAction'), danger: true }))) return;
    // Only differences, so what somebody else changed meanwhile stays.
    await saveSettings(changes(before, next), () => draft.saved(sent));
    toast(t('saved'), { type: 'success' });
  }, ['acme_email', 'report', 'server_ips']);
  $effect(() => {
    if (form.field('acme_email') || form.field('server_ips')) tab = 'certificates';
    else if (form.field('report')) tab = 'report';
  });
</script>

<form class="grid max-w-3xl gap-4" novalidate onsubmit={form.submit}>
  {#if disabled}<Notice>{t('onlyOwner')}</Notice>{/if}
  {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
  <SubTabs label={t('tabs')} items={(['security', 'certificates', 'report', 'languages'] as const).map((id) => ({ id, label: t(id) }))} bind:current={tab}>
    {#snippet children(current)}
      {#if current === 'security'}
        <Section title={t('security')}>
          <div class="grid gap-3 p-4">
            <Checkbox label={t('updates')} help={t('updatesHelp')} bind:checked={input.auto_security_updates} {disabled} />
            <Checkbox label={t('wayBack')} help={t('wayBackHelp')} bind:checked={input.php_way_back} {disabled} />
            <Checkbox label={t('backUp')} help={t('backUpHelp')} bind:checked={input.back_up_first} {disabled} />
            <Select label={t('restart')} bind:value={input.auto_restart_hour} help={t('restartHelp')} class="[&>select]:max-w-sm" {disabled} options={hours} />
            <Checkbox label={t('factor')} help={t('factorHelp')} bind:checked={input.require_2fa} {disabled} />
            <Checkbox label={t('signIn')} help={t('signInHelp')} bind:checked={input.sign_in_alerts} {disabled} />
          </div>
        </Section>
        <Section title={t('protocols')} text={t('protocolsHelp')}>
          <div class="grid gap-3 p-4">
            <Checkbox label={t('http2')} bind:checked={input.http2} {disabled} />
            <Checkbox label={t('http3')} help={t('http3Help')} bind:checked={input.http3} {disabled} />
          </div>
        </Section>
        {#if input.save_memory !== undefined}
          <Section title={t('memory')}>
            <div class="p-4"><Checkbox label={t('saveMemory')} help={t('saveMemoryHelp')} bind:checked={input.save_memory} {disabled} /></div>
          </Section>
        {/if}
      {:else if current === 'certificates'}
        <Section title={t('certificates')}>
          <div class="grid gap-4 p-4">
            <Checkbox label={t('auto')} help={t('autoHelp')} bind:checked={input.auto_certificates} {disabled} />
            <TextField label={t('email')} type="email" bind:value={input.acme_email} help={t('emailHelp')} maxlength={200} autocomplete="email" class="max-w-sm" {disabled} error={form.field('acme_email')} />
            <TextArea label={t('addresses')} bind:value={input.addresses} help={t('addressesHelp')} mono rows={2} spellcheck={false} class="max-w-sm" {disabled} error={form.field('server_ips')} />
            <Checkbox label={t('staging')} help={t('stagingHelp')} bind:checked={input.acme_staging} {disabled} />
          </div>
        </Section>
      {:else if current === 'report'}
        <Section title={t('report')}>
          {#snippet actions()}{#if allowed('listChannels')}<a class="link text-[13px]" href="/monitoring/channels">{t('channels')}</a>{/if}{/snippet}
          <div class="p-4">
            <Select label={t('often')} bind:value={input.report} help={t('reportHelp')} class="[&>select]:max-w-sm" {disabled} options={(['off', 'daily', 'weekly'] as const).map((value) => ({ value, label: t(value) }))} error={form.field('report')} />
          </div>
        </Section>
      {:else if current === 'languages'}
        <Section title={t('languages')} text={t('languagesText')}>
          <fieldset class="p-4">
            <legend class="sr-only">{t('languages')}</legend>
            <div class="grid gap-1 sm:grid-cols-3">
              {#each PACKS as [code, name] (code)}
                <label class="flex min-h-7 items-center gap-2 text-[13px]" lang={code}><input type="checkbox" class="checkbox" value={code} {disabled} bind:group={input.languages} />{name}</label>
              {/each}
            </div>
            <p class="help mt-2">{t('languagesHelp')}</p>
          </fieldset>
        </Section>
      {/if}
    {/snippet}
  </SubTabs>
  {#if !disabled}<div><SubmitButton label={t('save')} busy={form.busy} /></div>{/if}
</form>
