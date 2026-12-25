<script lang="ts">
  import { page } from '$app/state';
  import type { Job } from '#lib/api/types.ts';
  import AskButton from '#lib/features/assistant/AskButton.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { jobsPanel } from '#lib/jobs.svelte.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Notice from '#lib/ui/Notice.svelte';
  import type { Site } from './site.ts';

  const t = messages('sites.notice', {
    pending: 'This site is being set up. The page updates by itself when it is ready.', suspended: 'This site is suspended: visitors see a notice instead of its content.',
    failed: 'The server could not apply this site.', correct: 'Correct the settings', saveAgain: 'or apply them again there.', lastLog: 'Show the log of the last job', maintenance: 'Maintenance mode is on: visitors see a maintenance page.', settings: 'Open settings',
    running: 'In progress: {title}', log: 'Show log',
    lastError: 'The last change failed: {error}', ask: 'What is wrong with the site {name}, and how do I fix it?',
  });
  /** What a person has to know about the state of the site before anything else. */
  let { site, job, last }: { site: Site; /** The one that runs now. */ job?: Job; /** The newest one. */ last?: Job } = $props();
  const settings = $derived(`/sites/${site.id}/settings`);
</script>

{#snippet ask()}<AskButton subject={site.name} question={t('ask', { name: site.name })} />{/snippet}
{#if job}<Notice>{t('running', { title: job.title })}. {#if site.state === 'pending'}{t('pending')}{/if} <button type="button" class="link" onclick={() => jobsPanel.show(job.id)}>{t('log')}</button></Notice>{/if}
{#if site.state === 'pending'}{#if !job}<Notice>{t('pending')}</Notice>{/if}
{:else if site.state === 'failed'}<Notice type="error"><p class="font-medium">{t('failed')}</p>{#if site.last_error}<p class="mt-0.5 break-words">{site.last_error}</p>{/if}<p class="mt-0.5">{#if allowed('updateSite')}{#if page.url.pathname === settings}{t('correct')}{:else}<a class="link" href={settings}>{t('correct')}</a>{/if} {t('saveAgain')}{/if}{#if last}{' '}<button type="button" class="link" onclick={() => jobsPanel.show(last.id)}>{t('lastLog')}</button>{/if}</p><div class="mt-2 empty:hidden">{@render ask()}</div></Notice>
{:else if site.state === 'suspended'}<Notice type="warning">{t('suspended')}{#if site.last_error}<p class="mt-0.5 break-words">{t('lastError', { error: site.last_error })}</p>{/if}</Notice>
{:else if site.last_error}<Notice type="error">{t('lastError', { error: site.last_error })}<div class="mt-2 empty:hidden">{@render ask()}</div></Notice>
{:else if site.config.maintenance}<Notice type="warning">{t('maintenance')} <a class="link" href={settings}>{t('settings')}</a></Notice>{/if}
