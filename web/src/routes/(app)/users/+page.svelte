<script lang="ts">
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import DrivesOfPeople from '#lib/features/drives/DrivesOfPeople.svelte';
  import InviteList from '#lib/features/users/InviteList.svelte';
  import InviteUser from '#lib/features/users/InviteUser.svelte';
  import UserList from '#lib/features/users/UserList.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';

  const t = messages('users.page', { title: 'Users', invite: 'Invite a person' });
  let inviting = $state(false);
  /** "?invite=1" opens the dialog, for the search. */
  const wanted = $derived(allowed('inviteUser') && page.url.searchParams.has('invite'));
  function close() {
    inviting = false;
    if (wanted) void goto('/users', { replace: true, reset: false });
  }
</script>

<PageHeader title={t('title')}>
  {#snippet actions()}{#if allowed('inviteUser')}<button type="button" class="btn btn-sm btn-primary" onclick={() => (inviting = true)}><Icon name="plus" />{t('invite')}</button>{/if}{/snippet}
</PageHeader>
<Page>{#if allowed('listUsers')}<UserList />{#if allowed('listInvites')}<InviteList />{/if}{#if allowed('listAllDrives')}<DrivesOfPeople />{/if}{:else}<Forbidden />{/if}</Page>
{#if inviting || wanted}<InviteUser onclose={close} />{/if}
