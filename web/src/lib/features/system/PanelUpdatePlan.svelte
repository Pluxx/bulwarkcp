<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { Draft } from '#lib/draft.svelte.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';

  const t = messages('system.panelPlan', {
    automatic: 'Update BulwarkCP automatically', help: 'At night, after running backups, restores and other work of the panel. Deploys and app updates don’t hold it up, and an update that fixes a security problem waits one day at most. If a new version doesn’t work, the old one comes back by itself.',
    hour: 'Not before', hourHelp: 'By the clock of the server.', save: 'Save', saved: 'Saved', onlyOwner: 'Only an owner can change this.',
  });
  let { plan }: { plan: Schemas['PanelUpdatePlan'] } = $props();
  // svelte-ignore state_referenced_locally
  const draft = new Draft({ ...plan });
  const input = $derived(draft.value);
  $effect.pre(() => draft.follow({ ...plan }));
  const disabled = !allowed('setPanelUpdatePlan');
  const hours = Array.from({ length: 24 }, (_, hour) => ({ value: hour, label: `${String(hour).padStart(2, '0')}:00` }));

  const form = new Form(async () => {
    const sent = $state.snapshot(input);
    await ok(api.PUT('/system/panel-update', { body: sent }));
    draft.saved(sent);
    await queryClient.invalidateQueries({ queryKey: keys.system.panel });
    toast(t('saved'), { type: 'success' });
  }, ['hour']);
</script>

<form class="grid gap-3 border-t border-border pt-3" novalidate onsubmit={form.submit}>
  {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
  <Checkbox label={t('automatic')} help={disabled ? t('onlyOwner') : t('help')} bind:checked={input.automatic} {disabled} />
  {#if input.automatic}<Select label={t('hour')} help={t('hourHelp')} bind:value={input.hour} options={hours} class="[&>select]:max-w-40" {disabled} error={form.field('hour')} />{/if}
  {#if draft.dirty}<div><SubmitButton label={t('save')} busy={form.busy} /></div>{/if}
</form>
