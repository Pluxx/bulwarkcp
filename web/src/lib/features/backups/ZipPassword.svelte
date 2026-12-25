<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import Notice from '#lib/ui/Notice.svelte';
  import PasswordField from '#lib/ui/PasswordField.svelte';
  import Select from '#lib/ui/Select.svelte';
  import type { ZipMode } from './backup.ts';

  const t = messages('backups.zip', {
    label: 'Password of the ZIP files', keep: 'Keep the current one', make: 'New one, made by the panel and shown once', own: 'Choose my own', none: 'No password',
    help: 'Applies to new files. Older ones keep the password they were made with.', viewer: 'Windows itself can’t open encrypted ZIP files; 7-Zip can.', password: 'Your password', passwordHelp: '12 to 64 letters, digits and signs, without accents. Nobody can recover it, so store it outside this server.',
    open: 'Without a password, anybody who gets the file can read the site and its databases.', sent: 'These files leave this server without protection. Anybody who gets one, also at the storage provider, can read the site and its databases with all personal data.',
  });
  /** `leaves`: the files go to a place outside this server. */
  let { mode = $bindable(), password = $bindable(), encrypted, leaves, error }: { mode: ZipMode; password: string; encrypted: boolean; leaves: boolean; error?: string } = $props();
  const modes = $derived<ZipMode[]>([...(encrypted ? (['keep'] as const) : []), 'make', 'own', 'none']);
</script>

<Select label={t('label')} bind:value={mode} options={modes.map((value) => ({ value, label: t(value) }))} help={mode === 'none' ? t('help') : `${t('help')} ${t('viewer')}`} error={mode === 'own' ? undefined : error} />
{#if mode === 'own'}<PasswordField label={t('password')} name="zip-password" autocomplete="new-password" bind:value={password} help={t('passwordHelp')} {error} />{/if}
{#if mode === 'none'}<Notice type={leaves ? 'error' : 'warning'}>{leaves ? t('sent') : t('open')}</Notice>{/if}
