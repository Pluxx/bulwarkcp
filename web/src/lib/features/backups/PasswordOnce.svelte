<script lang="ts">
  import { onMount } from 'svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { saveText } from '#lib/save.ts';
  import { session } from '#lib/session.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import CopyButton from '#lib/ui/CopyButton.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import { passwordFile } from './backup.ts';

  const t = messages('backups.password', {
    title: 'Store this password now', lead: 'Without this password nobody can open the backups: not you, not an admin and not the storage provider.', why: 'The panel shows it only this once. If this server is lost, you need it to get your data back, so keep it somewhere else: in a password manager or on paper.',
    password: 'Password of the repository {name}', copy: 'Copy', download: 'Download as text', stored: 'Password stored outside this server', done: 'Done', fileTitle: 'Password of a BulwarkCP backup repository (restic)', fileWarning: 'Without this password the backups cannot be opened. Keep it outside the server.',
    publicKey: 'Key of the panel for the SFTP server', publicKeyHelp: 'Add this line to the file .ssh/authorized_keys of the SFTP user, or in the settings of the storage. Before that no backup can run. It is not a secret.',
    zipLead: 'Without this password nobody can open the new ZIP files: not you and not an admin.', zipPassword: 'Password of the ZIP files of {name}', zipTitle: 'Password of the BulwarkCP backups as ZIP files',
  });
  /** Without `repository` it is the password of ZIP files. `label`: instead of the name of the repository. */
  let { name, repository, label: own, password, publicKey, ondone }: { name: string; repository?: string; label?: string; password: string; publicKey?: string; ondone: () => void } = $props();
  const label = $derived(own ?? (repository ? t('password', { name }) : t('zipPassword', { name })));
  let stored = $state(false);
  onMount(() => session.stay()); // the session may end meanwhile

  const download = () => saveText(
    `backup-password-${name.toLowerCase().replace(/[^a-z0-9]+/g, '-')}.txt`,
    passwordFile({ title: repository ? t('fileTitle') : t('zipTitle'), warning: t('fileWarning') }, repository ? `${name}: ${repository}` : name, password),
  );
</script>

<!-- Leaving the page would lose the password for good. -->
<svelte:window onbeforeunload={(event) => !stored && event.preventDefault()} />

<Dialog title={t('title')} busy={!stored} onclose={ondone}>
  <div class="grid gap-4">
    <p class="flex items-start gap-2 text-[14px] font-medium"><Icon name="triangle-alert" class="mt-0.5 text-warning" />{repository ? t('lead') : t('zipLead')}</p>
    <section class="border border-warning" aria-label={label}>
      <h3 class="border-b border-border px-3 py-2 text-xs text-muted">{label}</h3>
      <p class="p-3 font-mono text-[14px] break-all select-all">{password}</p>
      <div class="flex flex-wrap gap-2 border-t border-border p-2">
        <CopyButton value={password} label={t('copy')} text />
        <button type="button" class="btn btn-sm" onclick={download}><Icon name="download" />{t('download')}</button>
      </div>
    </section>
    <p class="text-[13px] text-muted">{t('why')}</p>
    {#if publicKey}
      <section class="border border-border" aria-label={t('publicKey')}>
        <h3 class="border-b border-border px-3 py-2 text-xs text-muted">{t('publicKey')}</h3>
        <p class="p-3 font-mono text-xs break-all select-all">{publicKey}</p>
        <div class="flex flex-wrap items-center gap-2 border-t border-border p-2"><CopyButton value={publicKey} label={t('copy')} text /></div>
      </section>
      <p class="text-[13px] text-muted">{t('publicKeyHelp')}</p>
    {/if}
    <Checkbox label={t('stored')} bind:checked={stored} />
  </div>
  {#snippet footer()}<button type="button" class="btn btn-primary" disabled={!stored} onclick={ondone}>{t('done')}</button>{/snippet}
</Dialog>
