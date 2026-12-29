<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Notice from '#lib/ui/Notice.svelte';

  const t = messages('monitoring.forecast', { full: 'Disk {mount} is {used} % full and will be full in about one day, going by the last two weeks.|Disk {mount} is {used} % full and will be full in about {count} days, going by the last two weeks.' });
  const query = createQuery(() => ({ queryKey: keys.diskForecast, queryFn: () => ok(api.GET('/disk-forecast')), enabled: allowed('getDiskForecast'), staleTime: 10 * 60_000 }));
</script>

{#each query.data ?? [] as disk (disk.mount)}
  <Notice type={disk.days < 7 ? 'warning' : 'info'}>{t('full', { mount: disk.mount, used: Math.round(disk.used_percent), count: Math.max(1, Math.ceil(disk.days)) })}</Notice>
{/each}
