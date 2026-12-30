import { currentLocale } from './i18n/index.ts';

const cache = new Map<string, Intl.NumberFormat | Intl.DateTimeFormat | Intl.RelativeTimeFormat>();
function memo<T extends Intl.NumberFormat | Intl.DateTimeFormat | Intl.RelativeTimeFormat>(key: string, make: () => T): T {
  const id = `${currentLocale()} ${key}`;
  const found = cache.get(id) ?? make();
  cache.set(id, found);
  return found as T;
}

export function number(value: number, digits = 0): string {
  return memo(`n${digits}`, () => new Intl.NumberFormat(currentLocale(), { maximumFractionDigits: digits })).format(value);
}

/** Three significant digits: 1.42, 14.2, 142. */
function short(value: number): string {
  const size = Math.abs(value);
  return number(value, size >= 100 || Number.isInteger(value) ? 0 : size >= 10 ? 1 : 2);
}

const BYTE_UNITS = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB'];
export function bytes(value: number): string {
  let i = 0;
  let size = value;
  while (Math.abs(size) >= 1024 && i < BYTE_UNITS.length - 1) {
    size /= 1024;
    i++;
  }
  return `${i === 0 ? number(size) : short(size)} ${BYTE_UNITS[i]}`;
}

/** Name and first day of a month that begins at midnight on the server, whose time zone may be any from UTC-10 to UTC+13. */
export function serverMonth(start: number): { name: string; day: number; date: string } {
  const at = (start + 13.5 * 3600) * 1000; // the same day in UTC
  return {
    name: memo('sm', () => new Intl.DateTimeFormat(currentLocale(), { month: 'long', year: 'numeric', timeZone: 'UTC' })).format(at),
    day: new Date(at).getUTCDate(),
    date: memo('sd', () => new Intl.DateTimeFormat(currentLocale(), { dateStyle: 'medium', timeZone: 'UTC' })).format(at),
  };
}
/** API times are Unix seconds. */
export function dateTime(at: number): string {
  return memo('dt', () => new Intl.DateTimeFormat(currentLocale(), { dateStyle: 'medium', timeStyle: 'short' })).format(at * 1000);
}
export function date(at: number): string {
  return memo('d', () => new Intl.DateTimeFormat(currentLocale(), { dateStyle: 'medium' })).format(at * 1000);
}

const STEPS: [Intl.RelativeTimeFormatUnit, number][] = [['year', 31_536_000], ['month', 2_592_000], ['day', 86_400], ['hour', 3600], ['minute', 60]];
export function relative(at: number, now = Date.now() / 1000): string {
  const diff = at - now;
  const [unit, size] = STEPS.find(([, s]) => Math.abs(diff) >= s) ?? ['second', 1];
  if (unit === 'second' && Math.abs(diff) < 45) return memo('r', () => new Intl.RelativeTimeFormat(currentLocale(), { numeric: 'auto' })).format(0, 'second');
  return memo('r', () => new Intl.RelativeTimeFormat(currentLocale(), { numeric: 'auto' })).format(Math.trunc(diff / size), unit);
}

/** Length of a job: "8 s", "2 min 05 s", "1 h 04 min". */
export function duration(seconds: number): string {
  const s = Math.max(0, Math.round(seconds));
  if (s < 60) return `${s} s`;
  if (s < 3600) return `${Math.floor(s / 60)} min ${String(s % 60).padStart(2, '0')} s`;
  return `${Math.floor(s / 3600)} h ${String(Math.floor((s % 3600) / 60)).padStart(2, '0')} min`;
}

export type MetricUnit = 'percent' | 'bytes' | 'bytes_per_second' | 'per_second' | 'count' | 'celsius' | 'rpm' | 'watts' | 'volts' | 'megahertz' | 'seconds' | 'milliseconds';
const SUFFIX: Record<Exclude<MetricUnit, 'bytes' | 'bytes_per_second' | 'megahertz'>, string> = {
  percent: ' %', per_second: ' /s', count: '', celsius: ' °C', rpm: ' rpm', watts: ' W', volts: ' V', seconds: ' s', milliseconds: ' ms',
};

export function metric(value: number, unit: MetricUnit): string {
  if (unit === 'bytes') return bytes(value);
  if (unit === 'bytes_per_second') return `${bytes(value)}/s`;
  if (unit === 'seconds' && value >= 86_400) return `${number(value / 86_400, 1)} d`;
  if (unit === 'megahertz') return value >= 1000 ? `${number(value / 1000, 2)} GHz` : `${number(value)} MHz`;
  return short(value) + SUFFIX[unit];
}

/** Amounts of the AI provider, which bills in US dollars. */
export const dollars = (value: number): string => new Intl.NumberFormat(currentLocale(), { style: 'currency', currency: 'USD', maximumFractionDigits: 2, trailingZeroDisplay: 'stripIfInteger' }).format(value);

/** A whole hour of the day, "8 PM" or "20 Uhr"; 24 is midnight. */
export function clock(hour: number): string {
  return memo('h', () => new Intl.DateTimeFormat(currentLocale(), { hour: 'numeric' })).format(new Date(2026, 0, 1, hour));
}

/** Traffic as hosters bill it, in steps of 1000. */
export function traffic(value: number): string {
  const step = value >= 1e12 ? 1e12 : value >= 1e9 ? 1e9 : 1e6;
  return `${short(value / step)} ${step === 1e12 ? 'TB' : step === 1e9 ? 'GB' : 'MB'}`;
}

/** Speeds as sellers of servers and disks give them, in steps of 1000. */
const rate = (value: number, units: readonly string[]): string => {
  const step = value >= 1e9 ? 1e9 : value >= 1e6 ? 1e6 : 1e3;
  return `${number(value / step, value / step < 100 ? 1 : 0)} ${units[Math.log10(step) / 3 - 1]}`;
};
export const byteRate = (value: number): string => rate(value, ['kB/s', 'MB/s', 'GB/s']);
export const bitRate = (value: number): string => rate(value, ['kbit/s', 'Mbit/s', 'Gbit/s']);

/** A round time in words, for choices: "5 minutes", "1 hour". Others as in duration(). */
export function period(seconds: number): string {
  const [size, unit] = ([[86_400, 'day'], [3600, 'hour'], [60, 'minute']] as const).find(([size]) => seconds >= size && seconds % size === 0) ?? [];
  return unit ? new Intl.NumberFormat(currentLocale(), { style: 'unit', unit, unitDisplay: 'long' }).format(seconds / size) : duration(seconds);
}

export const capitalize = (text: string): string => text.charAt(0).toUpperCase() + text.slice(1);
