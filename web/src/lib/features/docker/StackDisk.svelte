<script lang="ts">
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { cleanUp, diskTotal, measureDisk } from './disk.ts';
  import type { Stack } from './stack.ts';

  const t = messages('docker.disk', {
    title: 'Disk use', volumes: 'Volumes', images: 'Images and cache', project: 'Project folder', total: 'Total', measured: 'Measured', never: 'Not measured yet. The panel counts once a day.', measure: 'Measure now', clean: 'Clean up',
  });
  let { stack, owned }: { stack: Stack; /** Belongs to an app, which looks after its images. */ owned: boolean } = $props();
  const disk = $derived(stack.disk);
  const settled = $derived(stack.state !== 'pending' && stack.state !== 'deleting');
  let busy = $state(false);
  async function run(work: () => Promise<unknown>) {
    if (busy) return;
    busy = true;
    await work();
    busy = false;
  }
</script>

<Section title={t('title')}>
  {#snippet actions()}
    <div class="flex flex-wrap gap-2">
      {#if settled && allowed('measureStackDisk')}<button type="button" class="btn btn-sm" disabled={busy} onclick={() => run(() => measureDisk(stack.id))}><Icon name="refresh" />{t('measure')}</button>{/if}
      {#if settled && !owned && allowed('cleanStack')}<button type="button" class="btn btn-sm" disabled={busy} onclick={() => run(() => cleanUp(stack))}><Icon name="trash" />{t('clean')}</button>{/if}
    </div>
  {/snippet}
  {#if disk}
    <dl class="grid grid-cols-[auto_1fr] gap-x-6 gap-y-1.5 px-4 py-3 text-[13px]">
      <dt class="text-muted">{t('volumes')}</dt><dd>{bytes(disk.volumes)}</dd>
      <dt class="text-muted">{t('images')}</dt><dd>{bytes(disk.images)}</dd>
      <dt class="text-muted">{t('project')}</dt><dd>{bytes(disk.project)}</dd>
      <dt class="font-medium">{t('total')}</dt><dd class="font-medium">{bytes(diskTotal(disk))}</dd>
      <dt class="text-muted">{t('measured')}</dt><dd><Time at={disk.measured_at} /></dd>
    </dl>
  {:else}<p class="px-4 py-3 text-[13px] text-muted">{t('never')}</p>{/if}
</Section>
