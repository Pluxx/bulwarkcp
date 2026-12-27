import { api, ok } from '#lib/api/client.ts';
import { keys } from '#lib/keys.ts';

/** The newest jobs, of one site or of all. */
export const jobsOptions = (site?: number) => ({ queryKey: keys.jobs.list(site ? { site } : {}), queryFn: () => ok(api.GET('/jobs', { params: { query: site ? { site_id: site } : {} } })) });
