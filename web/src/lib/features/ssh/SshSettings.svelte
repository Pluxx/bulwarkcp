<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { untrack } from 'svelte';
  import { Draft } from '#lib/draft.svelte.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Command from '#lib/ui/Command.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { command, effectsOf, inputOf, portTooHigh, sshOptions, type SshInput } from './ssh.ts';
  import SshCountdown from './SshCountdown.svelte';
  import { trial, tryChange } from './trial.svelte.ts';

  const t = messages('ssh', {
    now: 'In force', port: 'Port', root: 'Sign-in as root', password: 'Sign-in with a password', no: 'Not allowed', keys: 'Only with a key', yes: 'With a key or a password', allowed: 'Allowed', missing: 'No SSH server is installed',
    admins: 'Accounts that can become root', adminsText: 'Whoever signs in as one of them controls the whole server.', keyCount: 'one key|{count} keys', noKeys: 'No key', noAdmins: 'None found',
    noKey: 'None of these accounts has a key.', noKeyText: 'Sign-in with a password can only be switched off once one of them has a key. To add yours, run this on your computer:',
    foreign: 'Another setting on this server takes precedence', foreignText: 'It is in a file that the panel does not manage, for example in a “Match” block in /etc/ssh. For some accounts something else may apply than is shown here.',
    change: 'Change', passwordHelp: 'Keys are safer: attackers try passwords on every server all day.', badPort: 'Enter a number from 1 to 65535.', highPort: 'Choose a port below 1024. A site could listen on a higher one and pretend to be the SSH server.',
    stuck: 'The previous settings are not back yet', stuckText: 'Nobody confirmed the last change in time, and the server could not take it back so far. The panel goes on trying. The log says why.', log: 'Show log', again: 'Check again',
    save: 'Check the change…', nothing: 'Nothing has changed', onlyOwner: 'Only an owner can change this.',
    confirm: 'Change the SSH sign-in?', cancel: 'Cancel', apply: 'Try the change',
    effect_port: 'SSH answers on port {port} instead of {old}. This applies to everyone, also to SFTP for sites and to tunnels to this panel.', effect_passwordOff: 'Nobody can sign in with a password any more, only with a key.', effect_passwordOn: 'Every account with a password can sign in with it.',
    effect_rootNo: 'root can no longer sign in directly. Sign in with another account and use sudo.', effect_rootKeys: 'root can sign in only with a key.', effect_rootYes: 'root can also sign in with its password.',
    shutOut: 'Can no longer sign in: {names}', nobody: 'No account that can become root could sign in after this. Add a key first.', trial: 'Open connections stay. You then have two minutes to test the sign-in and to keep the change. Otherwise the previous settings come back.',
  });
  const query = createQuery(sshOptions);
  const owner = allowed('changeSsh');
  const draft = new Draft<Omit<SshInput, 'port'> & { port: number | null }>({ port: 22, root_login: 'keys', password_login: true });
  const input = $derived(draft.value);
  let asked = $state.raw<SshInput>();

  $effect.pre(() => {
    if (query.data) draft.follow(inputOf(query.data));
  });
  $effect(() => {
    const ssh = query.data;
    if (ssh) untrack(() => trial.resume(ssh.pending_until));
  });
  /** The time is over at the server, but the change is still there. */
  const stuck = $derived(Boolean(query.data?.pending_until) && !trial.running && !trial.settling && query.dataUpdatedAt >= trial.ended);
  const outcome = $derived(query.data && asked && effectsOf(inputOf(query.data), asked, query.data.admins));

  const form = new Form(async () => {
    const { port } = input;
    const valid = port !== null && Number.isInteger(port) && port >= 1 && port <= 65535;
    if (!form.check({ port: !valid ? t('badPort') : portTooHigh(port, query.data!.port) && t('highPort') })) return;
    if (!draft.dirty) return toast(t('nothing'));
    asked = { ...$state.snapshot(input), port: port! };
  }, ['port', 'root_login', 'password_login']);
  const apply = new Form(async () => {
    try {
      await tryChange(asked!);
      asked = undefined;
      draft.reset(); // follows the server again, also when the change goes back
    } catch (error) {
      asked = undefined; // so that a message appears at its field
      form.fail(error);
    }
  });
</script>

{#snippet fact(label: string, value: string)}<div class="min-w-0"><dt class="text-xs text-muted">{label}</dt><dd class="text-[13px] font-medium break-words">{value}</dd></div>{/snippet}

<Load {query} rows={6}>
  {#snippet children(ssh)}
    {#if !ssh.installed}
      <div class="card"><EmptyState icon="key" title={t('missing')} /></div>
    {:else}
      <div class="grid max-w-3xl gap-4">
        <SshCountdown {ssh} />
        {#if stuck}
          <Notice type="error">
            <h2 class="font-medium">{t('stuck')}</h2><p>{t('stuckText')}</p>
            <p class="mt-2 flex flex-wrap gap-2">
              {#if allowed('readSystemLog')}<a class="btn btn-sm" href="/system/log?source=panel">{t('log')}</a>{/if}
              <button type="button" class="btn btn-sm" aria-busy={query.isFetching} onclick={() => query.refetch()}>{t('again')}</button>
            </p>
          </Notice>
        {/if}
        {#if ssh.foreign}<Notice type="warning"><h2 class="font-medium">{t('foreign')}</h2><p>{t('foreignText')}</p></Notice>{/if}
        <Section title={t('now')}>
          <dl class="grid grid-cols-[repeat(auto-fit,minmax(min(100%,11rem),1fr))] gap-x-4 gap-y-2 p-4">
            {@render fact(t('port'), String(ssh.port))}
            {@render fact(t('root'), t(ssh.root_login === 'yes' && !ssh.password_login ? 'keys' : ssh.root_login))}
            {@render fact(t('password'), ssh.password_login ? t('allowed') : t('no'))}
          </dl>
        </Section>
        <Section title={t('admins')} text={t('adminsText')}>
          <ul class="divide-y divide-border border-t border-border">
            {#each ssh.admins as { user, keys } (user)}
              <li class="flex items-center gap-3 px-4 py-2 text-[13px]"><span class="min-w-0 flex-1 font-mono text-xs break-all">{user}</span><span class={keys ? '' : 'text-muted'}>{keys ? t('keyCount', { count: keys }) : t('noKeys')}</span></li>
            {:else}<li class="px-4 py-2 text-[13px] text-muted">{t('noAdmins')}</li>{/each}
          </ul>
        </Section>
        {#if !ssh.admins.some(({ keys }) => keys)}
          <Notice type="warning"><h2 class="font-medium">{t('noKey')}</h2><p class="mb-2">{t('noKeyText')}</p><Command value={command('ssh-copy-id', ssh.port, ssh.admins.find(({ user }) => user !== 'root')?.user ?? ssh.admins[0]?.user)} /></Notice>
        {/if}
        {#if !owner}<Notice>{t('onlyOwner')}</Notice>
        {:else if !trial.running && !trial.settling && !stuck}
          <Section title={t('change')}>
            <form class="grid gap-4 p-4" novalidate onsubmit={form.submit}>
              {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
              <TextField label={t('port')} type="number" min={1} max={65535} bind:value={input.port} class="max-w-40" required error={form.field('port')} />
              <Select label={t('root')} bind:value={input.root_login} class="max-w-sm" options={(['no', 'keys', 'yes'] as const).map((value) => ({ value, label: t(value) }))} error={form.field('root_login')} />
              <div>
                <Checkbox label={t('password')} help={t('passwordHelp')} bind:checked={input.password_login} />
                {#if form.field('password_login')}<p class="mt-1 text-xs text-danger" role="alert">{form.field('password_login')}</p>{/if}
              </div>
              <div><SubmitButton label={t('save')} busy={form.busy} /></div>
            </form>
          </Section>
        {/if}
      </div>
    {/if}
  {/snippet}
</Load>

{#if asked && outcome}
  {const { effects, shutOut, someone } = $derived(outcome)}
  <Dialog title={t('confirm')} onclose={() => (asked = undefined)} onsubmit={apply.submit} busy={apply.busy}>
    <div class="grid gap-3 text-[13px]">
      <ul class="grid list-disc gap-1.5 ps-4">
        {#each effects as effect (effect)}<li>{effect === 'port' ? t('effect_port', { port: String(asked.port), old: String(query.data!.port) }) : t(`effect_${effect}`)}</li>{/each}
      </ul>
      {#if !someone}<Notice type="error">{t('nobody')}</Notice>
      {:else}
        {#if shutOut.length}<Notice type="warning">{t('shutOut', { names: shutOut.join(', ') })}</Notice>{/if}
        <p class="text-muted">{t('trial')}</p>
      {/if}
    </div>
    {#snippet footer()}
      <button type="button" class="btn" onclick={() => (asked = undefined)}>{t('cancel')}</button>
      <SubmitButton label={t('apply')} busy={apply.busy} disabled={!someone} />
    {/snippet}
  </Dialog>
{/if}
