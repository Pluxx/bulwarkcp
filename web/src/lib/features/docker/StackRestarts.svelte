<script lang="ts">
  import { currentLocale, messages } from '#lib/i18n/index.ts';
  import { attempt } from '#lib/attempt.ts';
  import { serverZone } from '#lib/serverZone.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Section from '#lib/ui/Section.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { newRestart, saveRestart, timeOf, timeText, WEEK } from './restarts.ts';
  import type { Stack } from './stack.ts';

  const t = messages('docker.restarts', {
    title: 'Planned restarts', text: 'The stack restarts by itself at this time.', enabled: 'Restart on schedule', days: 'On these days', time: 'At', zone: 'Time of the server, {zone}.',
    warn: 'Warn the players', warnHelp: 'The players read your text 15, 5 and 1 minutes before.', message: 'Warning text', messageHelp: '{minutes} becomes the minutes left. Letters, numbers and .,:;!?()\'+- only.', save: 'Save', noDays: 'Choose at least one day.', noTime: 'Enter a time.',
  });
  let { stack }: { stack: Stack } = $props();
  const zone = serverZone();
  const weekday = (day: number) => new Intl.DateTimeFormat(currentLocale(), { weekday: 'long', timeZone: 'UTC' }).format(Date.UTC(2023, 0, 1 + day)); // 2023 began on a Sunday
  // A copy of what was saved when the section appeared: news about the stack must not undo what somebody is typing.
  // svelte-ignore state_referenced_locally
  let plan = $state(stack.restart ? { ...stack.restart, days: [...stack.restart.days] } : newRestart());
  // svelte-ignore state_referenced_locally
  let time = $state(timeText(plan));
  let busy = $state(false);
  let problem = $state<'noDays' | 'noTime'>();

  const setDay = (day: number, on: boolean) => (plan.days = on ? [...plan.days, day] : plan.days.filter((other) => other !== day));
  async function save(event: SubmitEvent) {
    event.preventDefault();
    const at = timeOf(time);
    problem = !plan.days.length ? 'noDays' : !at ? 'noTime' : undefined;
    if (problem || busy) return;
    busy = true;
    const warn = Boolean(stack.can_warn) && plan.warn;
    // A text nobody sees must not stop the form.
    await attempt(() => saveRestart(stack.id, { ...plan, ...at, warn, message: warn ? plan.message : newRestart().message }));
    busy = false;
  }
</script>

<Section title={t('title')} text={t('text')}>
  <form class="grid gap-3 px-4 py-3" onsubmit={save}>
    <Checkbox label={t('enabled')} bind:checked={plan.enabled} />
    {#if plan.enabled}
      <fieldset>
        <legend class="label">{t('days')}</legend>
        <div class="flex flex-wrap gap-x-4 gap-y-1">
          {#each WEEK as day (day)}<Checkbox label={weekday(day)} checked={plan.days.includes(day)} onchange={(on) => setDay(day, on)} />{/each}
        </div>
      </fieldset>
      <TextField label={t('time')} type="time" bind:value={time} class="max-w-40" help={zone.current ? t('zone', { zone: zone.current }) : undefined} error={problem ? t(problem) : undefined} />
      {#if stack.can_warn}
        <Checkbox label={t('warn')} help={t('warnHelp')} bind:checked={plan.warn} />
        {#if plan.warn}<TextField label={t('message')} bind:value={plan.message} maxlength={100} required help={t('messageHelp', { minutes: '{minutes}' })} />{/if}
      {/if}
    {/if}
    <div><SubmitButton label={t('save')} {busy} /></div>
  </form>
</Section>
