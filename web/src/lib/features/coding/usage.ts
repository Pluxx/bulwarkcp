import { messages } from '#lib/i18n/index.ts';
import type { Console } from './queries.ts';

const t = messages('coding.usage', { week: 'Week', days: '{count} d', hours: '{count} h', share: '{label}: {percent} %' });

export type Usage = Console['usage'][number];

/** The window of a limit, such as "5 h" or "Week"; a length of 0 is unknown, so the agent's name for it stands. */
export function windowOf({ name, minutes }: Usage): string {
  if (!minutes) return name;
  if (minutes === 10_080) return t('week');
  return minutes % 1440 === 0 ? t('days', { count: minutes / 1440 }) : t('hours', { count: Math.max(1, Math.round(minutes / 60)) });
}
export const shareOf = (usage: Usage) => t('share', { label: windowOf(usage), percent: usage.percent });
/** The limit that is closest to its end, as "41 %"; empty when nothing is known. */
export const highest = (consoles: readonly Console[]) => {
  const all = consoles.flatMap(({ usage }) => usage.map(({ percent }) => percent));
  return all.length ? `${Math.max(...all)} %` : '';
};
