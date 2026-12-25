<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { sitesOptions } from '#lib/features/sites/queries.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Notice from '#lib/ui/Notice.svelte';
  import { planState, plansOptions } from './backup.ts';

  const t = messages('backups.missing', { missing: 'One site has no backups yet.|{count} sites have no backups yet.', set: 'Set a schedule' });
  /** A target alone backs up nothing: leads to one schedule for every site without one. */
  const sites = createQuery(() => sitesOptions());
  const plans = createQuery(() => plansOptions());
  const without = $derived(plans.data && sites.data ? sites.data.filter(({ id }) => planState(plans.data, id) === 'none') : []);
</script>

{#if without.length}<Notice type="warning">{t('missing', { count: without.length })} <a class="link" href="/backups?site={without[0]!.id}{without.length > 1 ? '&all=1' : ''}">{t('set')}</a></Notice>{/if}
