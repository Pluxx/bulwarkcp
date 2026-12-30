<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { period } from '#lib/format.ts';
  import { currentLocale, messages } from '#lib/i18n/index.ts';
  import { serverZone } from '#lib/serverZone.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextArea from '#lib/ui/TextArea.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { timeOf, timeText, WEEK } from '../docker/restarts.ts';
  import type { Console } from './queries.ts';

  const t = messages('coding.plan', {
    title: 'Planned task', text: 'At this time the console wakes up, and the agent begins a new conversation with the task. If the console is awake then, the task is left out.', enabled: 'Start on schedule',
    task: 'Task', taskHelp: 'Say also what to do with the result, such as a commit on a branch.', days: 'On these days', time: 'At', zone: 'Time of the server, {zone}.', limit: 'Ends at the latest after', limitHelp: 'Limits what a run can cost. Opening the console lifts the limit.',
    asks: 'An agent that asks for permission waits for you. Allow it beforehand what it needs.', noDays: 'Choose at least one day.', noTime: 'Enter a time.', save: 'Save', cancel: 'Cancel',
  });
  const LIMITS = [15, 30, 60, 120, 240, 480];
  let { console, onsaved, onclose }: { console: Console; onsaved: () => unknown; onclose: () => void } = $props();
  const zone = serverZone();
  const weekday = (day: number) => new Intl.DateTimeFormat(currentLocale(), { weekday: 'long', timeZone: 'UTC' }).format(Date.UTC(2023, 0, 1 + day)); // 2023 began on a Sunday
  // The dialog lives as long as its question.
  // svelte-ignore state_referenced_locally
  let plan = $state(console.plan ? { ...console.plan, days: [...console.plan.days] } : { enabled: true, days: [...WEEK] as number[], hour: 5, minute: 0, task: '', limit_minutes: 60 });
  // svelte-ignore state_referenced_locally
  let time = $state(timeText(plan));
  const setDay = (day: number, on: boolean) => (plan.days = on ? [...plan.days, day] : plan.days.filter((other) => other !== day));

  const form = new Form(async () => {
    const at = timeOf(time);
    if (!form.check({ time: !plan.days.length ? t('noDays') : !at && t('noTime') })) return;
    await ok(api.PUT('/coding/consoles/{id}/plan', { params: { path: { id: console.id } }, body: { ...plan, ...at } }));
    onsaved();
    onclose();
  }, ['task', 'time']);
</script>

<Dialog title={t('title')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    <p class="text-[13px] text-muted">{t('text')}</p>
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <Checkbox label={t('enabled')} bind:checked={plan.enabled} />
    <TextArea label={t('task')} help={t('taskHelp')} bind:value={plan.task} maxlength={5000} required error={form.field('task')} />
    <fieldset>
      <legend class="label">{t('days')}</legend>
      <div class="flex flex-wrap gap-x-4 gap-y-1">
        {#each WEEK as day (day)}<Checkbox label={weekday(day)} checked={plan.days.includes(day)} onchange={(on) => setDay(day, on)} />{/each}
      </div>
    </fieldset>
    <TextField label={t('time')} type="time" bind:value={time} class="max-w-40" help={zone.current ? t('zone', { zone: zone.current }) : undefined} error={form.field('time')} />
    <Select label={t('limit')} help={t('limitHelp')} bind:value={() => String(plan.limit_minutes), (value) => (plan.limit_minutes = Number(value))} options={LIMITS.map((minutes) => ({ value: String(minutes), label: period(minutes * 60) }))} />
    <p class="text-xs text-muted">{t('asks')}</p>
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('save')} busy={form.busy} />
  {/snippet}
</Dialog>
