<script lang="ts">
  import { untrack } from 'svelte';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import DraftBox from '#lib/features/assistant/DraftBox.svelte';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { serverZone } from '#lib/serverZone.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { dateTimeIn, ownZone, sameClock } from '#lib/zones.ts';
  import { joinCommand, splitCommand } from './draft.ts';
  import { dayOptions, describeCalendar, fromCalendar, fromLocalInput, MINUTES, newSchedule, onceState, toCalendar, toLocalInput, type Every } from './schedule.ts';
  import { openSite } from './site.ts';

  const t = messages('sites.cronDialog', {
    add: 'Add a scheduled command', edit: 'Edit “{name}”', name: 'Name', nameHelp: 'What does it do? E.g. “Send mails”.', noName: 'Enter a name.', command: 'Command', commandHelp: 'Runs in the site’s files, without a shell: | > && do not work. To chain steps, put them in a script.', noCommand: 'Enter a command, e.g. php artisan schedule:run',
    every: 'How often?', minutes: 'Every few minutes', hour: 'Every hour', day: 'Every day', week: 'Every week', month: 'On the 1st of every month', custom: 'Own expression', once: 'Once', onceAt: 'Date and time', noDate: 'Enter a date and a time.', past: 'This time is over. Choose a later one.', ownZone: 'In your time zone, {zone}.', serverTime: 'On the server ({zone}) it is then {time}.', catchUp: 'Make up for missed runs', catchUpHelp: 'If the server was off at that time, the command runs once as soon as it is back.', interval: 'Interval', intervalValue: 'Every minute|Every {count} minutes', minute: 'At minute', time: 'At', weekday: 'On',
    expression: 'Calendar expression', expressionHelp: 'As systemd writes it, e.g. Mon..Fri *-*-* 08:30:00', noExpression: 'Enter an expression.', noTime: 'Enter a time.', badMinute: 'Enter a minute from 0 to 59.', summary: 'Runs: {text}', timeout: 'Stop after (minutes)', timeoutHelp: 'A command that hangs is ended after this time.', badTimeout: 'Enter 1 to 1440 minutes.',
    active: 'Active', alert: 'Alert on failure', alertHelp: 'You get an alert when a run fails. It closes when the runs are good again.', save: 'Save', cancel: 'Cancel',
  });
  let { cron, onclose, ondone }: { cron?: Schemas['CronJob']; onclose: () => void; ondone: () => unknown } = $props();
  const { id } = openSite()();
  // The dialog lives as long as its question.
  // svelte-ignore state_referenced_locally
  const start = cron;
  let name = $state(start?.name ?? '');
  let command = $state(joinCommand(start?.command ?? []));
  let schedule = $state(start ? fromCalendar(start.schedule) : newSchedule());
  let minutes = $state<number | null>(Math.max(1, Math.round((start?.timeout_s ?? 3600) / 60)));
  let enabled = $state(start?.enabled ?? true);
  let catchUp = $state(start?.catch_up ?? false);
  let alert = $state(start?.alert ?? true);
  let every = $state<Every | 'once'>(start?.once_at ? 'once' : untrack(() => schedule.every));
  let onceAt = $state(toLocalInput(start?.once_at || Math.ceil(Date.now() / 3_600_000) * 3600 + 3600));
  const EVERY = ['minutes', 'hour', 'day', 'week', 'month', 'custom', 'once'] as const;
  const server = serverZone();
  const zone = ownZone();
  const once = $derived(every === 'once' ? fromLocalInput(onceAt) : 0);
  const elsewhere = $derived(once && server.current && !sameClock(zone, server.current, once) ? server.current : undefined);
  function choose(next: typeof every) {
    every = next;
    if (next !== 'once') schedule.every = next;
  }

  const form = new Form(async () => {
    const words = splitCommand(command);
    const { custom, time } = schedule;
    // A time that is over stays only where nothing about it changes.
    const over = once * 1000 <= Date.now() && !(start?.once_at === once && (!enabled || onceState(start) !== 'planned'));
    if (!form.check({
      name: !name.trim() && t('noName'), command: !words.length && t('noCommand'), once_at: every === 'once' && ((Number.isNaN(once) && t('noDate')) || (over && t('past'))), schedule: every === 'once' ? false : every === 'custom' ? !custom.trim() && t('noExpression') : every !== 'minutes' && !/^\d\d:\d\d$/.test(time) && t(every === 'hour' ? 'badMinute' : 'noTime'),
      timeout_s: !(Number.isInteger(minutes) && minutes! >= 1 && minutes! <= 1440) && t('badTimeout'),
    })) return;
    // Seconds set elsewhere stay as they are unless the minutes were changed.
    const timeout_s = start && Math.max(1, Math.round(start.timeout_s / 60)) === minutes ? start.timeout_s : minutes! * 60;
    const body = { name: name.trim(), schedule: once ? '' : toCalendar(schedule), command: words, timeout_s, enabled, catch_up: catchUp, once_at: once, alert };
    await startJob(ok(start ? api.PUT('/sites/{site_id}/cron/{id}', { params: { path: { site_id: id, id: start.id } }, body }) : api.POST('/sites/{site_id}/cron', { params: { path: { site_id: id } }, body })));
    onclose();
    void ondone();
  }, ['name', 'command', 'schedule', 'once_at', 'timeout_s']);
  const minuteOf = () => Number(schedule.time.slice(3));
  const setMinute = (value: number | null) => (schedule.time = Number.isInteger(value) && value! >= 0 && value! <= 59 ? `00:${String(value).padStart(2, '0')}` : '');
</script>

<Dialog title={start ? t('edit', { name: start.name }) : t('add')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <TextField label={t('name')} help={t('nameHelp')} bind:value={name} maxlength={60} autocomplete="off" required error={form.field('name')} />
    <TextField label={t('command')} help={t('commandHelp')} bind:value={command} mono placeholder="php artisan schedule:run" autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('command')} />
    <div class="grid gap-4 sm:grid-cols-2">
      <Select label={t('every')} bind:value={() => every, choose} options={EVERY.map((value) => ({ value, label: t(value) }))} />
      {#if every === 'once'}
        <TextField label={t('onceAt')} type="datetime-local" bind:value={onceAt} help="{t('ownZone', { zone })}{elsewhere ? ` ${t('serverTime', { zone: elsewhere, time: dateTimeIn(once, elsewhere) })}` : ''}" required error={form.field('once_at')} />
      {:else if schedule.every === 'minutes'}
        <Select label={t('interval')} bind:value={schedule.minutes} options={MINUTES.map((value) => ({ value: value as number, label: t('intervalValue', { count: value }) }))} />
      {:else if schedule.every === 'hour'}
        <TextField label={t('minute')} type="number" min={0} max={59} step="1" bind:value={minuteOf, (value) => setMinute(value as number | null)} error={form.field('schedule')} />
      {:else if schedule.every === 'custom'}
        <TextField label={t('expression')} help={t('expressionHelp')} bind:value={schedule.custom} mono maxlength={100} autocomplete="off" autocapitalize="off" spellcheck={false} error={form.field('schedule')} />
      {:else}
        <div class="flex gap-3">
          {#if schedule.every === 'week'}<Select label={t('weekday')} bind:value={schedule.day} options={dayOptions()} class="flex-1" />{/if}
          <TextField label={t('time')} type="time" bind:value={schedule.time} class="flex-1" error={form.field('schedule')} />
        </div>
      {/if}
    </div>
    <DraftBox kind="cron" siteId={id} onvalue={(value) => { schedule = fromCalendar(value.trim()); every = schedule.every; }} />
    {#if every !== 'custom' && every !== 'once' && schedule.time}<p class="text-xs text-muted" role="status">{t('summary', { text: describeCalendar(toCalendar(schedule)) })}</p>{/if}
    <TextField label={t('timeout')} help={t('timeoutHelp')} type="number" min={1} max={1440} step="1" bind:value={minutes} class="max-w-56" error={form.field('timeout_s')} />
    <Checkbox label={t('catchUp')} help={t('catchUpHelp')} bind:checked={catchUp} />
    <Checkbox label={t('alert')} help={t('alertHelp')} bind:checked={alert} />
    <Checkbox label={t('active')} bind:checked={enabled} />
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('save')} busy={form.busy} />
  {/snippet}
</Dialog>
