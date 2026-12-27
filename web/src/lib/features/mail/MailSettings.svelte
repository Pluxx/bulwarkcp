<script lang="ts">
  import { maskEmails } from '#lib/mask.ts';
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { Draft } from '#lib/draft.svelte.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { number } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed, session } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import PasswordField from '#lib/ui/PasswordField.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import TextField from '#lib/ui/TextField.svelte';

  type Mail = Schemas['Mail'];
  type Row = Mail['sites'][number];
  const t = messages('mail', {
    provider: 'Mail provider', text: 'Sites hand their messages to this server, which sends them through your provider. No site learns the password.', setUp: 'Enter your provider before sites can send.',
    host: 'Mail server', port: 'Port', security: 'Encryption', starttls: 'STARTTLS, usually port 587', tls: 'TLS from the start, usually port 465', username: 'User name', password: 'Password', keep: 'A password is stored. Leave this empty to keep it.', sender: 'Sender', senderUse: 'Used when a site names no sender, or an address that is not its own.', limit: 'Messages per hour and site', limitHelp: 'Stops a hacked site from sending spam. A message counts once for each recipient.',
    needHost: 'Enter the mail server.', badPort: 'Enter a number from 1 to 65535.', badSender: 'Enter an email address.', badLimit: 'Enter a number from 1 to 100000.', save: 'Save provider', saved: 'Provider saved. Send a test to be sure it works.', onlyOwner: 'Only an owner can change the provider.',
    test: 'Test', testText: 'Sends a message to {email} with the saved settings.', send: 'Send test message', unsaved: 'Save your changes first.', sent: 'The provider has taken the test message. Look in your mailbox.',
    sites: 'Sites that may send', sitesText: 'The last 24 hours. The panel stores no recipients and no texts.', site: 'Site', ok: 'Sent', failed: 'Failed', refused: 'Over the limit', error: 'Last error', none: 'No site may send yet', noneText: 'Allow it in the settings of a site.',
  });
  const query = createQuery(() => ({ queryKey: keys.mail, queryFn: () => ok(api.GET('/mail')) }));
  const PORTS = { starttls: 587, tls: 465 } as const;
  type Input = Pick<Mail, 'host' | 'security' | 'username' | 'sender'> & { port: number | null; hourly_limit: number | null };
  const inputOf = ({ host, port, security, username, sender, hourly_limit }: Mail): Input => ({ host, port: port || PORTS[security], security, username, sender, hourly_limit: hourly_limit || 100 });
  const draft = new Draft<Input>({ host: '', port: 587, security: 'starttls', username: '', sender: '', hourly_limit: 100 });
  const input = $derived(draft.value);
  $effect.pre(() => {
    if (query.data) draft.follow(inputOf(query.data));
  });
  let password = $state('');
  const owner = allowed('setMail');
  const within = (value: number | null, max: number) => value !== null && Number.isInteger(value) && value >= 1 && value <= max;

  /** The usual port follows, one that somebody chose stays. */
  function choose(security: Mail['security']) {
    if (input.port === PORTS[input.security]) input.port = PORTS[security];
    input.security = security;
  }
  const form = new Form(async () => {
    const sent = $state.snapshot(input);
    if (!form.check({ host: !sent.host.trim() && t('needHost'), port: !within(sent.port, 65_535) && t('badPort'), sender: !/^\S+@\S+$/.test(sent.sender.trim()) && t('badSender'), hourly_limit: !within(sent.hourly_limit, 100_000) && t('badLimit') })) return;
    const body = { ...sent, host: sent.host.trim(), username: sent.username.trim(), sender: sent.sender.trim(), port: sent.port!, hourly_limit: sent.hourly_limit!, ...(password && { password }) };
    const fresh = await ok(api.PUT('/mail', { body }));
    password = '';
    draft.saved(sent);
    queryClient.setQueryData(keys.mail, fresh);
    toast(t('saved'), { type: 'success' });
  }, ['host', 'port', 'security', 'username', 'password', 'sender', 'hourly_limit']);
  const test = new Form(async () => {
    await ok(api.POST('/mail/test'));
    toast(t('sent'), { type: 'success' });
  }, []);

  const columns: Column<Row>[] = [
    { key: 'site', label: t('site'), value: (row) => row.site, cell: site },
    { key: 'sent', label: t('ok'), value: (row) => row.sent, cell: sent, num: true },
    { key: 'failed', label: t('failed'), value: (row) => row.failed, cell: failed, num: true },
    { key: 'refused', label: t('refused'), value: (row) => row.refused, cell: refused, num: true, from: 'sm' },
    { key: 'error', label: t('error'), value: (row) => row.last_error, cell: error, from: 'lg' },
  ];
</script>

{#snippet site(row: Row)}<a class="link break-all" href="/sites/{row.site_id}/settings">{row.site}</a>{/snippet}
{#snippet sent(row: Row)}{number(row.sent)}{/snippet}
{#snippet failed(row: Row)}<span class={row.failed ? 'font-semibold text-danger' : ''}>{number(row.failed)}</span>{/snippet}
{#snippet refused(row: Row)}<span class={row.refused ? 'font-semibold text-warning' : ''}>{number(row.refused)}</span>{/snippet}
{#snippet error(row: Row)}<span class="text-xs break-words">{row.last_error || '–'}</span>{/snippet}

<Load {query} rows={8}>
  {#snippet children(mail)}
    <div class="grid items-start gap-4 xl:grid-cols-[minmax(0,1fr)_26rem]">
      <div class="grid min-w-0 gap-2">
        <div><h2 class="text-[15px] font-semibold">{t('sites')}</h2><p class="text-[13px] text-muted">{t('sitesText')}</p></div>
        <Table label={t('sites')} rows={mail.sites} {columns} key={(row) => row.site_id} sort={{ key: 'sent', down: true }}>
          {#snippet empty()}<EmptyState icon="message" title={t('none')} text={t('noneText')} />{/snippet}
        </Table>
      </div>
      <div class="grid gap-4 max-xl:order-first">
        {#if !mail.host}<Notice type="warning">{t('setUp')}</Notice>{/if}
        {#if allowed('testMail') && mail.host}
          <Section title={t('test')} text={t('testText', { email: maskEmails(session.user?.email ?? '') })}>
            <form class="grid gap-3 p-4" onsubmit={test.submit}>
              {#if test.message}<Notice type="error">{test.message}</Notice>{/if}
              {#if draft.dirty || password}<p class="text-[13px] text-muted">{t('unsaved')}</p>{/if}
              <div><button type="submit" class="btn" disabled={draft.dirty || password !== ''} aria-busy={test.busy}>{t('send')}</button></div>
            </form>
          </Section>
        {/if}
        <Section title={t('provider')} text={t('text')}>
          <form class="grid gap-4 p-4" novalidate onsubmit={form.submit}>
            {#if !owner}<Notice>{t('onlyOwner')}</Notice>{/if}
            {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
            <TextField label={t('host')} bind:value={input.host} placeholder="smtp.example.com" maxlength={253} autocomplete="off" autocapitalize="off" spellcheck={false} required disabled={!owner} error={form.field('host')} />
            <Select label={t('security')} bind:value={() => input.security, choose} options={(['starttls', 'tls'] as const).map((value) => ({ value, label: t(value) }))} disabled={!owner} error={form.field('security')} />
            <TextField label={t('port')} type="number" min={1} max={65535} bind:value={input.port} class="max-w-40" required disabled={!owner} error={form.field('port')} />
            <TextField label={t('username')} bind:value={input.username} maxlength={200} autocomplete="off" autocapitalize="off" spellcheck={false} disabled={!owner} error={form.field('username')} />
            {#if owner}<PasswordField label={t('password')} name="mail-password" autocomplete="off" required={false} help={mail.password_set ? t('keep') : undefined} bind:value={password} error={form.field('password')} />{/if}
            <TextField label={t('sender')} type="email" bind:value={input.sender} help={t('senderUse')} maxlength={200} autocomplete="off" required disabled={!owner} error={form.field('sender')} />
            <TextField label={t('limit')} type="number" min={1} max={100000} bind:value={input.hourly_limit} help={t('limitHelp')} class="max-w-xs" required disabled={!owner} error={form.field('hourly_limit')} />
            {#if owner}<div><SubmitButton label={t('save')} busy={form.busy} /></div>{/if}
          </form>
        </Section>
      </div>
    </div>
  {/snippet}
</Load>
