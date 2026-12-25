<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import type { Policy } from './policy.ts';

  const t = messages('agents.summary', {
    all: 'All sites', sites: 'Sites: {names}', none: 'No sites', looks: 'Looks at status, logs and settings', files: 'Reads files of its sites', everyday: 'Restarts, backups and other everyday actions', change: 'Changes to settings, databases and deployments', destructive: 'Deleting and restoring data', asks: 'asks first', alone: 'on its own',
    other: 'Its own rules, written as text', until: 'until {date}',
  });
  /** What an agent may do, in words. */
  let { policy }: { policy: Policy | undefined } = $props();
  const rights = $derived(policy ? [t('looks'), ...(policy.files ? [t('files')] : []), ...([['everyday', policy.reversible], ['change', policy.change], ['destructive', policy.destructive]] as const).flatMap(([key, how]) => (how === 'off' ? [] : [`${t(key)} (${how === 'run' ? t('alone') : t('asks')})`]))] : []);
</script>

{#if policy}
  <p class="text-xs text-muted">{!policy.sites ? t('all') : policy.sites.length ? t('sites', { names: policy.sites.join(', ') }) : t('none')}{#if policy.expires}, {t('until', { date: policy.expires })}{/if}</p>
  <ul class="list-disc ps-4 text-xs text-muted">{#each rights as right (right)}<li>{right}</li>{/each}</ul>
{:else}<p class="text-xs text-muted">{t('other')}</p>{/if}
