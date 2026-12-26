import type { Schemas } from '#lib/api/types.ts';
import { dateTime } from '#lib/format.ts';
import { messages } from '#lib/i18n/index.ts';

const DAYS = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'] as const;
export type Every = 'minutes' | 'hour' | 'day' | 'week' | 'month' | 'custom';
/** What the dialog offers. `custom` is a systemd calendar expression. */
export type Schedule = { every: Every; minutes: number; time: string; day: (typeof DAYS)[number]; custom: string };

export const MINUTES = [1, 5, 10, 15, 30] as const;
export const newSchedule = (): Schedule => ({ every: 'day', minutes: 15, time: '03:00', day: 'Mon', custom: '' });

export function toCalendar({ every, minutes, time, day, custom }: Schedule): string {
  switch (every) {
    case 'minutes': return minutes === 1 ? '*:*' : `*:0/${minutes}`;
    case 'hour': return `*:${time.slice(3, 5)}`;
    case 'day': return `*-*-* ${time}:00`;
    case 'week': return `${day} *-*-* ${time}:00`;
    case 'month': return `*-*-01 ${time}:00`;
    case 'custom': return custom.trim();
  }
}

/** The inverse of toCalendar, also for systemd's short words; everything else stays `custom`. */
export function fromCalendar(text: string): Schedule {
  const plain = newSchedule();
  const words: Record<string, string> = { minutely: '*:*', hourly: '*:00', daily: '*-*-* 00:00:00', weekly: 'Mon *-*-* 00:00:00', monthly: '*-*-01 00:00:00' };
  const spec = words[text] ?? text;
  if (spec === '*:*') return { ...plain, every: 'minutes', minutes: 1 };
  const minutes = Number(/^\*:0?0\/(\d+)$/.exec(spec)?.[1]);
  if ((MINUTES as readonly number[]).includes(minutes)) return { ...plain, every: 'minutes', minutes };
  const hour = /^\*:([0-5]\d)$/.exec(spec);
  if (hour) return { ...plain, every: 'hour', time: `00:${hour[1]}` };
  const at = /^(?:(Mon|Tue|Wed|Thu|Fri|Sat|Sun) )?\*-\*-(\*|01) ([01]\d|2[0-3]):([0-5]\d)(?::00)?$/.exec(spec);
  if (!at || (at[1] && at[2] === '01')) return { ...plain, every: 'custom', custom: text };
  return { ...plain, every: at[1] ? 'week' : at[2] === '01' ? 'month' : 'day', time: `${at[3]}:${at[4]}`, ...(at[1] && { day: at[1] as Schedule['day'] }) };
}

const t = messages('sites.schedule', {
  minutes: 'Every minute|Every {count} minutes', hour: 'Every hour at minute {minute}', day: 'Every day at {time}', week: 'Every {day} at {time}', month: 'On the 1st of every month at {time}', once: 'Once, {time}',
  Mon: 'Monday', Tue: 'Tuesday', Wed: 'Wednesday', Thu: 'Thursday', Fri: 'Friday', Sat: 'Saturday', Sun: 'Sunday',
});
export const dayOptions = () => DAYS.map((value) => ({ value, label: t(value) }));

/** "Every day at 03:00"; an expression without a simple form is returned as it is. */
export function describeCalendar(text: string): string {
  const { every, minutes, time, day } = fromCalendar(text);
  switch (every) {
    case 'minutes': return t('minutes', { count: minutes });
    case 'hour': return t('hour', { minute: time.slice(3) });
    case 'day': return t('day', { time });
    case 'week': return t('week', { day: t(day), time });
    case 'month': return t('month', { time });
    case 'custom': return text;
  }
}

type Cron = Pick<Schemas['CronJob'], 'schedule' | 'once_at' | 'last_run'>;
/** When a command runs, also one that runs only once. */
export const describeRuns = ({ schedule, once_at }: Pick<Cron, 'schedule' | 'once_at'>): string => (once_at ? t('once', { time: dateTime(once_at) }) : describeCalendar(schedule));

/** Of a command that runs once; undefined for the others. Its timer may start it a little late, and a run by hand before its time doesn't count. */
export function onceState({ once_at: at, last_run }: Cron, now = Date.now() / 1000): 'planned' | 'done' | 'missed' | undefined {
  if (!at) return undefined;
  if (unixTime(last_run) >= at - 1) return 'done';
  return at + 120 < now ? 'missed' : 'planned';
}

/** Its only time is over, so there is nothing left to switch on or off. */
export const isSpent = (cron: Cron): boolean => ['done', 'missed'].includes(onceState(cron) ?? '');

const two = (value: number) => String(value).padStart(2, '0');
/** Unix time as a field for date and time holds it, in the time zone of the browser. */
export function toLocalInput(at: number): string {
  const day = new Date(at * 1000);
  return `${day.getFullYear()}-${two(day.getMonth() + 1)}-${two(day.getDate())}T${two(day.getHours())}:${two(day.getMinutes())}`;
}
/** NaN when the field is empty or incomplete. */
export const fromLocalInput = (text: string): number => Math.floor(new Date(text).getTime() / 1000);

/** All that the server stores of a command; without this a change of one setting would lose the others. */
export const cronInput = ({ name, schedule, command, timeout_s, enabled, catch_up, once_at }: Schemas['CronJob']): Schemas['CronInput'] => ({ name, schedule, command, timeout_s, enabled, ...(catch_up && { catch_up }), ...(once_at && { once_at }) });

/** The API sends run times as text; 0 when there is none. */
export const unixTime = (text: string | undefined): number => (text ? Math.floor(Date.parse(text) / 1000) || 0 : 0);
