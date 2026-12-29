<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { date } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import AddTarget, { type Created } from './AddTarget.svelte';
  import { isCloud, targetsOptions, type CloudKind, type Target } from './backup.ts';
  import CloudSignIn from './CloudSignIn.svelte';
  import TargetCheck from './TargetCheck.svelte';
  import NoBackups from './NoBackups.svelte';
  import PasswordOnce from './PasswordOnce.svelte';

  const t = messages('backups.targets', {
    label: 'Backup targets', add: 'Add target', intro: 'A target is a place for backups. Each has its own password. The panel uses it to write backups, but you need it to open them when this server is gone.', name: 'Name', repository: 'Address', kind: 'Kind', s3: 'S3 storage', b2: 'Backblaze B2', rest: 'REST server', local: 'This server', gdrive: 'Google Drive', onedrive: 'OneDrive', connected: 'Connected', ended: 'Access ended', again: 'Connect again', againOf: 'Connect {name} again', reconnected: 'Connected again', created: 'Added', check: 'Check', checkText: 'A check looks for damage, reads a part of the data back, and reads the newest snapshot of each site in full, as a restore would. Nothing is restored. Storage providers may charge for the download.', actions: 'Actions', remove: 'Remove {name}',
    none: 'No backup targets', noneText: 'Add a place for backups, best on another server. Then choose it for each site.', noneAsk: 'An admin can add one.', removeTitle: 'Remove the target {name}?', removeBody: 'The panel forgets its address and password. The backups stay there, and only the password you stored opens them.', removeAction: 'Remove target', removed: 'Target removed',
  });
  const query = createQuery(() => targetsOptions());
  let adding = $state(false);
  let created = $state.raw<Created>();
  let renewing = $state.raw<Target>();

  async function remove({ id, name }: Target) {
    if (!(await confirmAction({ title: t('removeTitle', { name }), body: t('removeBody'), action: t('removeAction'), danger: true, typed: name }))) return;
    await attempt(async () => {
      await ok(api.DELETE('/backup-targets/{id}', { params: { path: { id } } }));
      await queryClient.invalidateQueries({ queryKey: keys.backupTargets });
      toast(t('removed'), { type: 'success' });
    });
  }
  const columns: Column<Target>[] = [
    { key: 'name', label: t('name'), value: (x) => x.name, cell: name },
    { key: 'kind', label: t('kind'), value: (x) => t(x.kind), from: 'sm' },
    { key: 'repository', label: t('repository'), value: (x) => x.repository, cell: repository, from: 'sm' },
    { key: 'check', label: t('check'), value: (x) => x.last_check_ok_at, cell: check },
    { key: 'created', label: t('created'), value: (x) => x.created_at, cell: added, from: 'md' },
    ...(allowed('deleteBackupTarget') ? [{ key: 'actions', label: t('actions'), quiet: true, num: true, cell: actions }] : []),
  ];
</script>

{#snippet repository(target: Target)}<span class="font-mono text-xs break-all">{target.repository}</span>{/snippet}
{#snippet check(target: Target)}<TargetCheck {target} />{/snippet}
{#snippet added(target: Target)}{date(target.created_at)}{/snippet}
{#snippet name(target: Target)}
  <span class="block">{target.name}</span>
  <span class="block font-mono text-xs break-all text-muted sm:hidden">{target.repository}</span>
  {#if isCloud(target.kind)}
    <span class="mt-1 flex flex-wrap items-center gap-2"><State state={target.signed_out ? 'failed' : 'ok'} label={target.signed_out ? t('ended') : t('connected')} />
    {#if allowed('startCloudSignIn')}<button type="button" class="btn btn-sm" aria-label={t('againOf', { name: target.name })} onclick={() => (renewing = target)}><Icon name="refresh" />{t('again')}</button>{/if}</span>
  {/if}
{/snippet}
{#snippet actions(target: Target)}<button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('remove', { name: target.name })} title={t('remove', { name: target.name })} onclick={() => remove(target)}><Icon name="trash" /></button>{/snippet}
{#snippet addButton()}<button type="button" class="btn btn-sm btn-primary" onclick={() => (adding = true)}><Icon name="plus" />{t('add')}</button>{/snippet}

<p class="max-w-prose text-[13px] text-muted">{t('intro')}</p>
<p class="max-w-prose text-[13px] text-muted">{t('checkText')}</p>
<Load {query} rows={3}>
  {#snippet children(targets)}
    {#if targets.length}<NoBackups />{/if}
    <Table label={t('label')} rows={targets} {columns} key={(x) => x.id} toolbar={allowed('createBackupTarget') ? addButton : undefined}>
      {#snippet empty()}<EmptyState icon="archive" title={t('none')} text={allowed('createBackupTarget') ? t('noneText') : t('noneAsk')} />{/snippet}
    </Table>
  {/snippet}
</Load>
{#if renewing}
  <CloudSignIn kind={renewing.kind as CloudKind} again={renewing.id} onclose={() => (renewing = undefined)} onconnected={() => ((renewing = undefined), toast(t('reconnected'), { type: 'success' }))} />
{:else if created}
  <PasswordOnce {...created} ondone={() => (created = undefined)} />
{:else if adding}
  <AddTarget onclose={() => (adding = false)} oncreated={(next) => ((created = next), (adding = false))} />
{/if}
