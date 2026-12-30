<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';

  const t = messages('monitoring.trafficPlan', {
    title: 'Count traffic by month', enabled: 'Count the traffic of this server', enabledHelp: 'Takes one small reading a minute. Counting starts now; earlier traffic isn’t known.',
    limit: 'Included traffic in GB', limitHelp: '1 TB is 1000 GB. You get an alert at 80 and at 100 %. Empty means no limit.', badLimit: 'Enter a whole number up to 100000000.',
    received: 'Received data counts, too', receivedHelp: 'Most hosters count only what the server sends.', day: 'First day of the month', dayHelp: 'The day on which your hoster starts a new month, from 1 to 28. After a change, the current month can start counting again.', badDay: 'Enter a day from 1 to 28.',
    cancel: 'Cancel', save: 'Save', saved: 'Settings saved',
  });
  let { plan, onclose }: { plan: Schemas['TrafficPlan']; onclose: () => void } = $props();
  // svelte-ignore state_referenced_locally
  const input = $state<{ enabled: boolean; limit: number | null; received: boolean; day: number | null }>({ enabled: plan.enabled || !plan.limit_gb, limit: plan.limit_gb || null, received: plan.received, day: plan.start_day });

  const form = new Form(async () => {
    const { enabled, received, limit, day } = $state.snapshot(input);
    const whole = (value: number | null, most: number) => value !== null && Number.isInteger(value) && value >= 1 && value <= most;
    if (!form.check({ limit_gb: Boolean(limit) && !whole(limit, 100_000_000) && t('badLimit'), start_day: !whole(day, 28) && t('badDay') })) return;
    await ok(api.PUT('/metrics/traffic', { body: { enabled, received, limit_gb: limit ?? 0, start_day: day! } }));
    await queryClient.invalidateQueries({ queryKey: keys.metrics.traffic });
    toast(t('saved'), { type: 'success' });
    onclose();
  }, ['limit_gb', 'start_day']);
</script>

<Dialog title={t('title')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <Checkbox label={t('enabled')} help={t('enabledHelp')} bind:checked={input.enabled} />
    <TextField label={t('limit')} type="number" min={1} max={100_000_000} step={1} bind:value={input.limit} help={t('limitHelp')} class="max-w-xs" disabled={!input.enabled} error={form.field('limit_gb')} />
    <Checkbox label={t('received')} help={t('receivedHelp')} bind:checked={input.received} disabled={!input.enabled} />
    <TextField label={t('day')} type="number" min={1} max={28} step={1} bind:value={input.day} help={t('dayHelp')} class="max-w-xs" disabled={!input.enabled} error={form.field('start_day')} />
  </div>
  {#snippet footer()}<button type="button" class="btn" onclick={onclose}>{t('cancel')}</button><SubmitButton label={t('save')} busy={form.busy} />{/snippet}
</Dialog>
