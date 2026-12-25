import type { Job } from '#lib/api/types.ts';
import { messages } from '#lib/i18n/index.ts';

const t = messages('sites.builds', {
  'composer-install': 'Install PHP packages (composer install)', 'npm-ci': 'Install Node packages (npm ci)', 'npm-build': 'Build the frontend (npm run build)', 'asset-map-compile': 'Compile Symfony’s asset map', 'artisan-migrate': 'Laravel: update the database', 'artisan-optimize': 'Laravel: fill the caches',
  'doctrine-migrate': 'Symfony: update the database', 'symfony-cache': 'Symfony: warm up the cache', 'typo3-setup': 'TYPO3: update database and caches', 'django-migrate': 'Django: update the database', 'django-static': 'Django: collect static files',
});
type Step = Parameters<typeof t>[0];

/** The order steps make sense in: packages, assets, database, caches. Which ones the server runs comes with the Git settings. */
export const STEPS = ['composer-install', 'npm-ci', 'npm-build', 'asset-map-compile', 'artisan-migrate', 'doctrine-migrate', 'typo3-setup', 'django-migrate', 'django-static', 'artisan-optimize', 'symfony-cache'] as const satisfies Step[];
export const stepLabel = (step: string) => ((STEPS as readonly string[]).includes(step) ? t(step as Step) : step);

/** Steps that make sense for a kind of site; the dialog offers the others apart from them. */
export function stepsFor(kind: string, step: string): boolean {
  if (step.startsWith('npm-')) return true;
  return kind === 'app' ? step.startsWith('django-') : kind === 'php' && !step.startsWith('django-');
}

/** The steps to offer: the server's in their sensible order, after chosen ones it does not list. */
export function offeredSteps(available: readonly string[], chosen: readonly string[]): string[] {
  const rank = (one: string) => (STEPS as readonly string[]).indexOf(one);
  return [...chosen.filter((step) => !available.includes(step)), ...available.toSorted((a, b) => rank(a) - rank(b))];
}

/** Adds or removes a step and keeps the sensible order; steps this version does not know stay in front. */
export function toggleStep(steps: readonly string[], step: string): string[] {
  const next = steps.includes(step) ? steps.filter((one) => one !== step) : [...steps, step];
  const rank = (one: string) => (STEPS as readonly string[]).indexOf(one);
  return next.sort((a, b) => rank(a) - rank(b));
}

/** The newest deploy, if it failed. `jobs`: newest first, as the API lists them. */
export function failedDeploy(jobs: readonly Job[] | undefined): Job | undefined {
  const last = jobs?.find(({ kind }) => kind === 'site.deploy');
  return last?.state === 'failed' ? last : undefined;
}

/** Release ids are UTC times: "20261224030012". */
export function releaseTime(id: string): number {
  const parts = /^(\d{4})(\d\d)(\d\d)(\d\d)(\d\d)(\d\d)$/.exec(id);
  if (!parts) return 0;
  const [, year, month, day, hour, minute, second] = parts;
  return Date.parse(`${year}-${month}-${day}T${hour}:${minute}:${second}Z`) / 1000;
}

/** Forms git understands: https://…, ssh://… and git@host:path. */
export const isRepository = (text: string) => /^(https:\/\/|ssh:\/\/)[^\s/]+\/\S+$/.test(text) || /^[\w.-]+@[\w.-]+:[^\s/]\S*$/.test(text);
