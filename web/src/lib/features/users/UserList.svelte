<script lang="ts">
  import { maskEmails } from '#lib/mask.ts';
  import Email from '#lib/ui/Email.svelte';
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction, type Confirmation } from '#lib/confirm.svelte.ts';
  import { usageTexts } from '#lib/features/customer/limits.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed, session } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Load from '#lib/ui/Load.svelte';
  import Menu, { type MenuItem } from '#lib/ui/Menu.svelte';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import { saveAccess, usersOptions } from './access.ts';
  import EditUser from './EditUser.svelte';
  import { choosesSites, roleHelp, roleName, ROLES } from './roles.ts';
  import { tip } from '#lib/ui/tip.ts';

  type User = Schemas['User'];
  const t = messages('users', {
    label: 'Users', filter: 'Filter users', person: 'Person', role: 'Role', sites: 'Sites', all: 'All', count: 'one site|{count} sites', factor: 'Second factor', passkeys: 'one passkey|{count} passkeys', app: 'App', state: 'State', active: 'Active', disabled: 'Disabled', you: 'You', missing: 'Missing', actions: 'Actions', more: 'Actions for {name}',
    edit: 'Change access', disable: 'Disable account', enable: 'Enable account', reset: 'Reset second factor', remove: 'Delete account',
    disableTitle: 'Disable the account of {name}?', disableBody: 'The person can’t sign in any more, and API tokens of the account stop working. You can enable it again.', disableCustomer: 'The person can’t sign in any more, and their sites go offline: visitors see a notice instead. When you enable the account, the sites come back.', wasDisabled: 'Account disabled', wasEnabled: 'Account enabled',
    resetTitle: 'Reset the second factor of {name}?', resetBody: 'Passkeys, authenticator app and recovery codes are removed, API tokens are deleted and the person is signed out. At the next sign-in the password is enough to set up a new one, so make sure that it is really this person who asks.', wasReset: 'Second factor reset',
    removeTitle: 'Delete the account of {name}?', removeBody: 'Access, sessions and API tokens end at once. Sites and entries in the audit log stay.', removed: 'Account deleted',
  });
  const query = createQuery(usersOptions);
  let editing = $state.raw<User>();
  const nameOf = (user: User) => maskEmails(user.name || user.email);

  async function act(question: Confirmation | undefined, call: () => Promise<unknown>, done: string) {
    if (question && !(await confirmAction(question))) return;
    await attempt(async () => {
      await call();
      await queryClient.invalidateQueries({ queryKey: keys.users });
      toast(done, { type: 'success' });
    });
  }
  function setDisabled(user: User, disabled: boolean) {
    const question = { title: t('disableTitle', { name: nameOf(user) }), body: user.customer ? t('disableCustomer') : t('disableBody'), action: t('disable'), danger: true };
    return act(disabled ? question : undefined, () => saveAccess(user, { disabled }), disabled ? t('wasDisabled') : t('wasEnabled'));
  }
  function actionsOf(user: User): MenuItem[] {
    const name = nameOf(user);
    const params = { params: { path: { id: user.id } } };
    const edit: MenuItem = { label: t('edit'), icon: 'pencil', run: () => (editing = user) };
    if (user.id === session.user?.id) return [edit, { label: t('factor'), icon: 'key', href: '/account' }];
    return [
      edit,
      { label: t('reset'), icon: 'smartphone', run: () => void act({ title: t('resetTitle', { name }), body: t('resetBody'), action: t('reset'), danger: true }, () => ok(api.DELETE('/users/{id}/second-factor', params)), t('wasReset')) },
      user.disabled ? { label: t('enable'), icon: 'play', run: () => void setDisabled(user, false) } : { label: t('disable'), icon: 'ban', run: () => void setDisabled(user, true) },
      { label: t('remove'), icon: 'trash', danger: true, separated: true, run: () => void act({ title: t('removeTitle', { name }), body: t('removeBody'), action: t('remove'), danger: true, typed: name }, () => ok(api.DELETE('/users/{id}', params)), t('removed')) },
    ];
  }
  const factorText = (user: User) => [user.passkeys && t('passkeys', { count: user.passkeys }), user.totp && t('app')].filter(Boolean).join(', ');
  const columns = $derived<Column<User>[]>([
    { key: 'person', label: t('person'), value: (u) => `${u.name} ${u.email}`, cell: person },
    { key: 'role', label: t('role'), value: (u) => ROLES.indexOf(u.role), cell: role },
    { key: 'sites', label: t('sites'), value: (u) => (choosesSites(u.role) ? u.site_ids.length : Infinity), cell: sites, from: 'md' },
    { key: 'factor', label: t('factor'), value: factorText, cell: factor, from: 'md' },
    { key: 'state', label: t('state'), value: (u) => u.disabled, cell: status, from: 'sm' },
    ...(allowed('updateUser') ? [{ key: 'actions', label: t('actions'), quiet: true, cell: actions, num: true }] : []),
  ]);
</script>

{#snippet person(user: User)}
  <span class="font-medium">{maskEmails(user.name)}</span>{#if user.id === session.user?.id}{' '}<span class="badge badge-accent">{t('you')}</span>{/if}
  <span class="block text-xs text-muted"><Email email={user.email} /></span>
  {#if user.disabled}<span class="block text-xs text-subtle sm:hidden">{t('disabled')}</span>{/if}
{/snippet}
{#snippet role(user: User)}<span {...tip(roleHelp(user.role))}>{roleName(user.role)}</span>{/snippet}
{#snippet sites(user: User)}{#if user.customer}{#each usageTexts(user.customer) as text (text)}<span class="block text-xs">{text}</span>{/each}{:else}{choosesSites(user.role) ? t('count', { count: user.site_ids.length }) : t('all')}{/if}{/snippet}
{#snippet factor(user: User)}{#if factorText(user)}{factorText(user)}{:else}<State state="warning" label={t('missing')} />{/if}{/snippet}
{#snippet status(user: User)}<State state={user.disabled ? 'disabled' : 'active'} label={user.disabled ? t('disabled') : t('active')} />{/snippet}
{#snippet actions(user: User)}<Menu label={t('more', { name: nameOf(user) })} items={actionsOf(user)} />{/snippet}

<Load {query}>
  {#snippet children(rows)}<Table label={t('label')} {rows} {columns} key={(u) => u.id} {nameOf} filter={rows.length > 5 ? t('filter') : undefined} />{/snippet}
</Load>
{#if editing}<EditUser user={editing} onclose={() => (editing = undefined)} />{/if}
