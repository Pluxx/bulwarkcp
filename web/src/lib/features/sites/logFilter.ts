export const STATUSES = ['2xx', '3xx', '4xx', '5xx'] as const;
/** Hours back from now. */
export const SPANS = [1, 24, 168] as const;
export type LogFilter = {
  search: string;
  /** Only of visits. */
  status?: (typeof STATUSES)[number];
  hours?: (typeof SPANS)[number];
  /** Unix seconds; 0 where the time span has no start or no end. */
  from: number;
  to: number;
};

const time = (text: string | null) => (/^\d{1,11}$/.test(text ?? '') ? Number(text) : 0);

/** The filter in an address; what makes no sense there is ignored. */
export function readFilter(params: Pick<URLSearchParams, 'get'>, log: string): LogFilter {
  const status = log === 'access' ? STATUSES.find((one) => one === params.get('status')) : undefined;
  const hours = SPANS.find((one) => String(one) === params.get('hours'));
  const [from, to] = hours ? [0, 0] : [time(params.get('from')), time(params.get('to'))];
  return { search: (params.get('search') ?? '').trim().slice(0, 200), ...(status && { status }), ...(hours && { hours }), from, to };
}

/** The address of a log with its filter. */
export function logAddress(log: string, { search, status, hours, from, to }: LogFilter): string {
  const params = new URLSearchParams({ log });
  for (const [name, value] of Object.entries({ search: search.trim(), status: log === 'access' && status, hours, from, to })) if (value) params.set(name, String(value));
  return `?${params}`;
}

export const isFiltered = ({ search, status, hours, from, to }: LogFilter): boolean => Boolean(search || status || hours || from || to);

/** What the server is asked for. "The last hour" moves along with the clock. */
export const toQuery = ({ search, status, hours, from, to }: LogFilter, now = Date.now() / 1000) => ({
  ...(search && { search }), ...(status && { status }), ...(hours ? { from: Math.floor(now) - hours * 3600 } : from && { from }), ...(to && { to }),
});
