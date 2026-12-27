<script lang="ts">
  import { maskEmails } from '#lib/mask.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { changes } from '#lib/draft.svelte.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { refreshSession, session } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import { saveAccess } from './access.ts';
  import AccessFields from './AccessFields.svelte';
  import { LIMIT_FIELDS, limitProblems, toLimitDraft, toLimits } from './limits.ts';

  const t = messages('users.edit', { title: 'Access of {name}', self: 'This is your own account. With a lower role you can’t undo this yourself.', cancel: 'Cancel', save: 'Save access', saved: 'Access saved' });
  let { user, onclose }: { user: Schemas['User']; onclose: () => void } = $props();
  // svelte-ignore state_referenced_locally
  let role = $state(user.role);
  // svelte-ignore state_referenced_locally
  let sites = $state([...user.site_ids]);
  // svelte-ignore state_referenced_locally
  let limits = $state(toLimitDraft(user.customer?.limits));
  const input = () => $state.snapshot({ role, site_ids: sites, limits });
  const before = input();
  const self = $derived(user.id === session.user?.id);

  const form = new Form(async () => {
    if (role === 'customer' && !form.check(limitProblems(limits))) return;
    const changed = changes(before, input());
    // Suggested limits count as chosen when somebody becomes a customer.
    const customer = role === 'customer' && (changed.limits || changed.role) ? toLimits(limits) : undefined;
    await saveAccess(user, { role: changed.role, site_ids: changed.site_ids, customer });
    await Promise.all([queryClient.invalidateQueries({ queryKey: keys.users }), self && refreshSession()]);
    toast(t('saved'), { type: 'success' });
    onclose();
  }, ['site_ids', ...LIMIT_FIELDS]);
</script>

<Dialog title={t('title', { name: maskEmails(user.name || user.email) })} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    {#if self}<Notice type="warning">{t('self')}</Notice>{/if}
    <AccessFields bind:role bind:sites bind:limits existing={user.role === 'customer'} error={(name) => form.field(name)} />
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('save')} busy={form.busy} />
  {/snippet}
</Dialog>
