<script lang="ts">
  import { goto } from '$app/navigation';
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { session } from '#lib/session.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import AdminFields from './AdminFields.svelte';
  import { loginOf, started } from './started.svelte.ts';
  import { newSetup, setupProblems } from './wordpress.ts';

  const t = messages('sites.wordpressDialog', {
    title: 'Install WordPress', text: 'The public folder of the site has to be empty. If the site has no database in its environment yet, it gets a MariaDB database.', install: 'Install WordPress', cancel: 'Cancel',
  });
  let { id, onclose }: { id: number; onclose: () => void } = $props();
  let setup = $state(newSetup(session.user?.email));

  const form = new Form(async () => {
    if (!form.check(setupProblems(setup))) return;
    const job = await startJob(ok(api.POST('/sites/{site_id}/wordpress', { params: { path: { site_id: id } }, body: { ...setup } })));
    started.set(id, { job, login: loginOf('wordpress', setup) });
    onclose();
    await goto(`/sites/${id}`);
  }, ['title', 'admin_user', 'admin_email', 'admin_password']);
</script>

<Dialog title={t('title')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <p class="text-[13px] text-muted">{t('text')}</p>
    <AdminFields bind:setup error={(field) => form.field(field)} />
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('install')} busy={form.busy} />
  {/snippet}
</Dialog>
