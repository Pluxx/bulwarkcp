<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { feature } from '#lib/session.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import PasswordField from '#lib/ui/PasswordField.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { isCloud, KINDS, repositoryOf, type CloudKind, type Kind } from './backup.ts';
  import CloudSignIn, { type NewCloudTarget } from './CloudSignIn.svelte';

  const t = messages('backups.add', {
    title: 'Add backup target', name: 'Name', noName: 'Enter a name.', kind: 'Where to store backups', s3: 'S3 storage', b2: 'Backblaze B2', rest: 'restic REST server', local: 'This server', gdrive: 'Google Drive', onedrive: 'OneDrive', next: 'Next', address: 'Address', bucket: 'Bucket and folder', folder: 'Folder name', example: 'Example: {example}', noAddress: 'Fill in this field.',
    localWarning: 'Backups on the same server help against mistakes, but not when the disk fails or the server is broken into. Add a target elsewhere as well.', AWS_ACCESS_KEY_ID: 'Access key ID', AWS_SECRET_ACCESS_KEY: 'Secret access key', B2_ACCOUNT_ID: 'Key ID', B2_ACCOUNT_KEY: 'Application key', RESTIC_REST_USERNAME: 'User name', RESTIC_REST_PASSWORD: 'Password',
    exists: 'This repository exists already', existsHelp: 'For example from an earlier server. Otherwise the panel creates it with a new password.', password: 'Password of the repository', noPassword: 'Enter the password of the existing repository.', encrypted: 'Backups are encrypted before they leave this server.', submit: 'Add target', cancel: 'Cancel',
  });
  export type Created = { name: string; repository: string; password: string };
  let { onclose, oncreated }: { onclose: () => void; oncreated: (created: Created) => void } = $props();
  let name = $state('');
  let kind = $state<Kind | CloudKind>('s3');
  let address = $state('');
  let exists = $state(false);
  let password = $state('');
  let credentials = $state<Record<string, string>>({ AWS_ACCESS_KEY_ID: '', AWS_SECRET_ACCESS_KEY: '', B2_ACCOUNT_ID: '', B2_ACCOUNT_KEY: '', RESTIC_REST_USERNAME: '', RESTIC_REST_PASSWORD: '' });
  const current = $derived(isCloud(kind) ? { example: 'BulwarkCP', credentials: [] } : KINDS[kind]);
  const kinds = [...(Object.keys(KINDS) as Kind[]), ...(feature('cloud') ? (['gdrive', 'onedrive'] as const) : [])];
  let cloud = $state.raw<NewCloudTarget>();

  const form = new Form(async () => {
    const own = current.credentials;
    // A REST server may work without sign-in.
    const missing = kind === 'rest' ? [] : own.filter((field) => !credentials[field.name]!.trim());
    if (!form.check({ name: !name.trim() && t('noName'), repository: !address.trim() && t('noAddress'), password: exists && !password && t('noPassword'), ...Object.fromEntries(missing.map((field) => [field.name, t('noAddress')])) })) return;
    if (isCloud(kind)) {
      cloud = { kind, name: name.trim(), folder: address.trim(), ...(exists && { password }) };
      return;
    }
    const repository = repositoryOf(kind, address);
    const env = own.map((field) => ({ name: field.name, value: credentials[field.name]!.trim() })).filter((entry) => entry.value);
    const created = await ok(api.POST('/backup-targets', { body: { name: name.trim(), repository, ...(env.length && { env }), ...(exists && { password }) } }));
    void queryClient.invalidateQueries({ queryKey: keys.backupTargets });
    oncreated({ name: name.trim(), repository, password: created.password });
  }, ['name', 'repository', 'password']);
</script>

<Dialog title={t('title')} size="sm" {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <TextField label={t('name')} bind:value={name} maxlength={60} autocomplete="off" required error={form.field('name')} />
    <Select label={t('kind')} bind:value={kind} options={kinds.map((value) => ({ value, label: t(value) }))} />
    {#if kind === 'local'}<Notice type="warning">{t('localWarning')}</Notice>{/if}
    <TextField label={t(({ s3: 'address', rest: 'address', b2: 'bucket', local: 'folder', gdrive: 'folder', onedrive: 'folder' } as const)[kind])} help={t('example', { example: current.example })} bind:value={address} mono autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('repository')} />
    {#each current.credentials as field (field.name)}
      {#if field.secret}
        <PasswordField label={t(field.name as 'B2_ACCOUNT_KEY')} name="target-{field.name}" autocomplete="off" bind:value={credentials[field.name]!} required={kind !== 'rest'} error={form.field(field.name)} />
      {:else}
        <TextField label={t(field.name as 'B2_ACCOUNT_ID')} bind:value={credentials[field.name]!} mono autocomplete="off" autocapitalize="off" spellcheck={false} required={kind !== 'rest'} error={form.field(field.name)} />
      {/if}
    {/each}
    <Checkbox label={t('exists')} help={t('existsHelp')} bind:checked={exists} />
    {#if exists}<PasswordField label={t('password')} name="repository-password" autocomplete="off" bind:value={password} error={form.field('password')} />{/if}
    <p class="text-xs text-muted">{t('encrypted')}</p>
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={isCloud(kind) ? t('next') : t('submit')} busy={form.busy} />
  {/snippet}
</Dialog>
{#if cloud}{const fresh = $derived(cloud)}<CloudSignIn kind={fresh.kind} {fresh} onclose={() => (cloud = undefined)} onconnected={(secret) => oncreated({ name: fresh.name, repository: `${fresh.kind}:${fresh.folder}`, password: secret ?? '' })} />{/if}
