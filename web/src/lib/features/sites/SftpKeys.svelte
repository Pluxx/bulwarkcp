<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { mayUseShell } from '#lib/features/customer/limits.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { isCustomer, session } from '#lib/session.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import CopyButton from '#lib/ui/CopyButton.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Field from '#lib/ui/Field.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { run } from './actions.ts';
  import { openSite } from './site.ts';

  const t = messages('sites.sftp', {
    connect: 'Connect', connectText: 'With an SFTP program such as FileZilla, Cyberduck or WinSCP', host: 'Server', port: 'Port', portText: '22, unless SSH was moved to another one', user: 'User', folder: 'Folder', copyHost: 'Copy the server name', copyUser: 'Copy the user name', keysOnly: 'Sign-in works with SSH keys only, there is no password. The user can reach the files of this site and nothing else, and cannot open a shell.', keysOnlyShell: 'Sign-in works with SSH keys only, there is no password. The user can reach the files of this site and nothing else.',
    shellCommand: 'For a shell, run this in a terminal', copyCommand: 'Copy the command', shellText: 'Works with the keys marked SSH. The key decides which site opens; the shell runs as the user of the site, with the limits of the site.', shell: 'SSH', shellLabel: 'Also for a shell over SSH', shellHelp: 'Such a key can belong to one site only.', commands: 'Commands', commandsLabel: 'Also for single commands and rsync', commandsHelp: 'For deployment tools. Whoever has this key can change and run everything in this site, without a person at a terminal. Use a key of its own for each tool.', commandsText: 'For one command or rsync, with a key marked Commands',
    label: 'SSH keys', name: 'Name', fingerprint: 'Fingerprint', added: 'Added', actions: 'Actions', add: 'Add key', none: 'No keys yet', noneText: 'Add the public key of each computer that may change files over SFTP.', remove: 'Remove the key {name}',
    addTitle: 'Add an SSH key', nameHelp: 'Whose computer is it? E.g. “Dana’s laptop”.', noName: 'Enter a name.', key: 'Public key', keyHelp: 'The content of a file such as ~/.ssh/id_ed25519.pub. To create one, run ssh-keygen -t ed25519.', noKey: 'This is not a public key. It starts with ssh-ed25519, ssh-rsa or ecdsa-sha2.', private: 'This is a private key. Never share it: paste the content of the file that ends in .pub.', save: 'Add key', cancel: 'Cancel',
    removeTitle: 'Remove the key “{name}”?', removeBody: 'This computer can no longer sign in over SFTP.', removeBodyShell: 'This computer can no longer sign in over SFTP or open a shell over SSH.', removeAction: 'Remove key',
  });
  type Key = Schemas['SshKey'];
  const { id, name: siteName } = openSite()();
  const params = { path: { site_id: id } };
  const key = keys.sites.sub(id, 'ssh-keys');
  const query = createQuery(() => ({ queryKey: key, queryFn: () => ok(api.GET('/sites/{site_id}/ssh-keys', { params })) }));
  let adding = $state(false);
  let name = $state('');
  let publicKey = $state('');
  let shell = $state(false);
  let commands = $state(false);
  const mayShell = $derived(mayUseShell());

  const form = new Form(async () => {
    const text = publicKey.trim();
    if (!form.check({ name: !name.trim() && t('noName'), public_key: (/PRIVATE KEY/.test(text) && t('private')) || (!/^(ssh-(ed25519|rsa)|ecdsa-sha2-\S+|sk-\S+) \S+/.test(text) && t('noKey')) })) return;
    await startJob(ok(api.POST('/sites/{site_id}/ssh-keys', { params, body: { name: name.trim(), public_key: text, ...(mayShell && { shell }), ...(mayShell && shell && !isCustomer() && { commands }) } })));
    adding = false;
    await queryClient.invalidateQueries({ queryKey: key });
  }, ['name', 'public_key']);
  function add() {
    name = publicKey = '';
    shell = commands = false;
    adding = true;
  }
  async function remove(one: Key) {
    if (!(await confirmAction({ title: t('removeTitle', { name: one.name }), body: one.shell ? t('removeBodyShell') : t('removeBody'), action: t('removeAction'), danger: true }))) return;
    if (await run(ok(api.DELETE('/sites/{site_id}/ssh-keys/{id}', { params: { path: { site_id: id, id: one.id } } })))) await queryClient.invalidateQueries({ queryKey: key });
  }
  const host = $derived(session.info?.hostname || location.hostname);
  const command = $derived(`ssh webspace@${host}`);
  const columns: Column<Key>[] = [
    { key: 'name', label: t('name'), value: (one) => one.name, cell: nameCell },
    { key: 'fingerprint', label: t('fingerprint'), quiet: true, cell: fingerprint, from: 'md' },
    { key: 'added', label: t('added'), value: (one) => one.created_at, cell: added, from: 'sm' },
    { key: 'actions', label: t('actions'), quiet: true, cell: actionCell, num: true },
  ];
</script>

{#snippet nameCell(one: Key)}<span class="font-medium">{one.name}</span>{#if one.shell}{' '}<span class="badge">{t('shell')}</span>{/if}{#if one.commands}{' '}<span class="badge">{t('commands')}</span>{/if}{/snippet}
{#snippet fingerprint(one: Key)}<span class="font-mono text-xs break-all">{one.fingerprint}</span>{/snippet}
{#snippet added(one: Key)}<Time at={one.created_at} />{/snippet}
{#snippet actionCell(one: Key)}<button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('remove', { name: one.name })} onclick={() => remove(one)}><Icon name="trash" /></button>{/snippet}

<Section title={t('connect')} text={t('connectText')}>
  <dl class="grid gap-x-8 gap-y-2 px-4 py-3 text-[13px] sm:grid-cols-2 lg:grid-cols-4">
    <div class="min-w-0"><dt class="text-xs text-muted">{t('host')}</dt><dd class="flex items-center gap-1 font-mono"><span class="min-w-0 break-all">{host}</span><CopyButton value={host} label={t('copyHost')} /></dd></div>
    <div class="min-w-0"><dt class="text-xs text-muted">{t('port')}</dt><dd class="flex min-h-7 items-center">{t('portText')}</dd></div>
    <div class="min-w-0"><dt class="text-xs text-muted">{t('user')}</dt><dd class="flex items-center gap-1 font-mono"><span class="min-w-0 break-all">s_{siteName}</span><CopyButton value="s_{siteName}" label={t('copyUser')} /></dd></div>
    <div class="min-w-0"><dt class="text-xs text-muted">{t('folder')}</dt><dd class="flex min-h-7 items-center font-mono">/app</dd></div>
  </dl>
  <p class="border-t border-border px-4 py-2 text-xs text-muted">{mayShell ? t('keysOnlyShell') : t('keysOnly')}</p>
  {#if mayShell}
    <div class="border-t border-border px-4 py-3 text-[13px]">
      <p class="text-xs text-muted">{t('shellCommand')}</p>
      <p class="flex items-center gap-1 font-mono"><span class="min-w-0 break-all">{command}</span><CopyButton value={command} label={t('copyCommand')} /></p>
      <p class="text-xs text-muted">{t('shellText')}</p>
      {#if query.data?.some((one) => one.commands)}
        <p class="mt-2 text-xs text-muted">{t('commandsText')}</p>
        <p class="font-mono break-all">rsync -a public/ webspace@{host}:/srv/sites/{siteName}/app/public/</p>
      {/if}
    </div>
  {/if}
</Section>
<Load {query} rows={3}>
  {#snippet children(list)}
    <Table label={t('label')} rows={list} {columns} key={(one) => one.id}>
      {#snippet toolbar()}<button type="button" class="btn btn-sm btn-primary" onclick={add}><Icon name="plus" />{t('add')}</button>{/snippet}
      {#snippet empty()}<EmptyState icon="key" title={t('none')} text={t('noneText')} />{/snippet}
    </Table>
  {/snippet}
</Load>

{#if adding}
  <Dialog title={t('addTitle')} onclose={() => (adding = false)} onsubmit={form.submit} busy={form.busy}>
    <div class="grid gap-4">
      {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
      <TextField label={t('name')} help={t('nameHelp')} bind:value={name} maxlength={60} autocomplete="off" required error={form.field('name')} />
      <Field label={t('key')} help={t('keyHelp')} required error={form.field('public_key')}>
        {#snippet children(control)}<textarea class="textarea font-mono text-xs" rows="4" maxlength="8192" autocomplete="off" autocapitalize="off" spellcheck="false" placeholder="ssh-ed25519 AAAA…" {...control} bind:value={publicKey}></textarea>{/snippet}
      </Field>
      {#if mayShell}<Checkbox label={t('shellLabel')} help={t('shellHelp')} bind:checked={shell} />{/if}
      {#if mayShell && shell && !isCustomer()}<Checkbox label={t('commandsLabel')} help={t('commandsHelp')} bind:checked={commands} />{/if}
    </div>
    {#snippet footer()}
      <button type="button" class="btn" onclick={() => (adding = false)}>{t('cancel')}</button>
      <SubmitButton label={t('save')} busy={form.busy} />
    {/snippet}
  </Dialog>
{/if}
