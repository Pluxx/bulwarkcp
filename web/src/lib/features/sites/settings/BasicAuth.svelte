<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import PasswordField from '#lib/ui/PasswordField.svelte';
  import Section from '#lib/ui/Section.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { refreshSite, run } from '../actions.ts';
  import type { Site } from '../site.ts';

  const t = messages('sites.basicAuth', {
    title: 'Password protection', intro: 'Visitors have to sign in with a name and a password. Changes here are saved at once.', none: 'Everyone can open the site without a password.', add: 'Add login', addTitle: 'Add a login', changeTitle: 'New password for “{user}”', change: 'Change password', changeOf: 'Change password of {user}', remove: 'Remove the login {user}',
    user: 'User name', userHelp: 'Letters, digits and . _ @ -', noUser: 'Use letters, digits and . _ @ - for the user name.', taken: 'This login exists already.', password: 'Password', passwordHelp: '8 to 72 characters. It cannot be shown later.', noPassword: 'Use 8 to 72 characters.', save: 'Save login', cancel: 'Cancel',
    below: 'The password is asked for only below {paths}.', removeTitle: 'Remove the login “{user}”?', removeBody: 'This person can no longer open the site.', removeLast: 'This is the last login. Without it, everyone can open the site.', removeAction: 'Remove login', pathsFirst: 'This is the last login. First empty the list of paths that ask for the password, and save.',
  });
  let { site }: { site: Site } = $props();
  const users = $derived(site.config.basic_auth_users);
  const params = $derived({ path: { site_id: site.id } });
  /** '' adds a login, a name changes its password. */
  let editing = $state<string>();
  let user = $state('');
  let password = $state('');

  function open(name: string) {
    editing = user = name;
    password = '';
  }
  const form = new Form(async () => {
    const bytes = new TextEncoder().encode(password).length;
    if (!form.check({ user: (!/^[A-Za-z0-9._@-]{1,64}$/.test(user) && t('noUser')) || (!editing && users.includes(user) && t('taken')), password: (bytes < 8 || bytes > 72) && t('noPassword') })) return;
    await startJob(ok(api.PUT('/sites/{site_id}/basic-auth', { params, body: { user, password } })));
    editing = undefined;
    password = '';
    await refreshSite(site.id);
  }, ['user', 'password']);
  async function remove(name: string) {
    if (users.length === 1 && site.config.protected_paths?.length) return void toast(t('pathsFirst'), { type: 'error' });
    if (!(await confirmAction({ title: t('removeTitle', { user: name }), body: t(users.length === 1 ? 'removeLast' : 'removeBody'), action: t('removeAction'), danger: true }))) return;
    if (await run(ok(api.DELETE('/sites/{site_id}/basic-auth', { params: { ...params, query: { user: name } } })))) await refreshSite(site.id);
  }
</script>

<Section title={t('title')} text={t('intro')}>
  {#snippet actions()}<button type="button" class="btn btn-sm" onclick={() => open('')}><Icon name="plus" />{t('add')}</button>{/snippet}
  {#if users.length === 0}<p class="p-4 text-[13px] text-muted">{t('none')}</p>{/if}
  {#if users.length && site.config.protected_paths?.length}<p class="px-4 pb-2 text-[13px] break-words">{t('below', { paths: site.config.protected_paths.join(', ') })}</p>{/if}
  <ul class="divide-y divide-border">
    {#each users as name (name)}
      <li class="flex items-center gap-2 px-4 py-1.5 text-[13px]">
        <span class="min-w-0 flex-1 truncate font-mono">{name}</span>
        <button type="button" class="btn btn-ghost btn-sm" aria-label={t('changeOf', { user: name })} onclick={() => open(name)}>{t('change')}</button>
        <button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('remove', { user: name })} title={t('remove', { user: name })} onclick={() => remove(name)}><Icon name="trash" /></button>
      </li>
    {/each}
  </ul>
</Section>

{#if editing !== undefined}
  <Dialog title={editing ? t('changeTitle', { user: editing }) : t('addTitle')} size="sm" onclose={() => (editing = undefined)} onsubmit={form.submit} busy={form.busy}>
    <div class="grid gap-4">
      {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
      {#if !editing}<TextField label={t('user')} help={t('userHelp')} bind:value={user} maxlength={64} mono autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('user')} />{/if}
      <PasswordField label={t('password')} help={t('passwordHelp')} bind:value={password} autocomplete="new-password" error={form.field('password')} />
    </div>
    {#snippet footer()}
      <button type="button" class="btn" onclick={() => (editing = undefined)}>{t('cancel')}</button>
      <SubmitButton label={t('save')} busy={form.busy} />
    {/snippet}
  </Dialog>
{/if}
