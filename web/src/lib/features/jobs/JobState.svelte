<script lang="ts">
  import type { Job } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { isPlanned } from '#lib/jobs.svelte.ts';
  import State from '#lib/ui/State.svelte';

  const t = messages('jobs.state', { planned: 'Planned' });
  let { job }: { job: Job } = $props();
</script>

<State state={job.state} label={isPlanned(job) ? t('planned') : undefined} />
