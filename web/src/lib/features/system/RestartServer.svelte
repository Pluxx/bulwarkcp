<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ApiError, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { dateTime } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { systemOptions } from './queries.ts';

  const t = messages('system.reboot', {
    open: 'Restart server…', title: 'Restart the server', body: 'All sites, databases and this panel are offline for about a minute.', when: 'When', now: 'Now, in one minute', at: 'At {hour}:00', atHelp: 'In the time zone of the server. The next time it is this hour.',
    type: 'Type “{name}” to confirm', wrong: 'This is not the name of this server.', force: 'Restart anyway', forceHelp: 'The running work is cut off.', submit: 'Restart server', cancel: 'Cancel', planned: 'The server restarts {time}',
  });
  const NOW = -1;
  const system = createQuery(systemOptions);
  let open = $state(false);
  let when = $state(NOW);
  let typed = $state('');
  let force = $state(false);
  /** The server refused because of running work. */
  let blocked = $state(false);

  function show() {
    when = NOW;
    typed = '';
    force = blocked = false;
    form.check({});
    form.message = undefined;
    open = true;
  }
  const form = new Form(async () => {
    const hostname = typed.trim();
    if (!form.check({ hostname: hostname !== system.data?.hostname && t('wrong') })) return;
    try {
      const { at } = await ok(api.POST('/system/reboot', { body: { hostname, ...(when !== NOW && { hour: when }), ...(force && { force }) } }));
      open = false;
      toast(t('planned', { time: dateTime(at) }), { type: 'success' });
      await queryClient.invalidateQueries({ queryKey: keys.system.info });
    } catch (error) {
      blocked ||= error instanceof ApiError && error.code === 'busy';
      throw error;
    }
  }, ['hostname', 'hour']);
</script>

{#if system.data && !system.data.reboot_at}<button type="button" class="btn btn-sm" onclick={show}><Icon name="rotate-ccw" />{t('open')}</button>{/if}
{#if open}
  <Dialog title={t('title')} size="sm" onclose={() => (open = false)} onsubmit={form.submit} busy={form.busy}>
    <div class="grid gap-4">
      {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
      <p class="text-[13px] text-muted">{t('body')}</p>
      <Select label={t('when')} help={when === NOW ? undefined : t('atHelp')} bind:value={when} options={[{ value: NOW, label: t('now') }, ...Array.from({ length: 24 }, (_, hour) => ({ value: hour, label: t('at', { hour: String(hour).padStart(2, '0') }) }))]} error={form.field('hour')} />
      <TextField label={t('type', { name: system.data?.hostname ?? '' })} bind:value={typed} mono autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('hostname')} />
      {#if blocked}<Checkbox label={t('force')} help={t('forceHelp')} bind:checked={force} />{/if}
    </div>
    {#snippet footer()}
      <button type="button" class="btn" onclick={() => (open = false)}>{t('cancel')}</button>
      <SubmitButton label={t('submit')} busy={form.busy} danger />
    {/snippet}
  </Dialog>
{/if}
