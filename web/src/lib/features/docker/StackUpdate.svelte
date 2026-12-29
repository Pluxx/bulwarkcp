<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { clock } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Select from '#lib/ui/Select.svelte';
  import State from '#lib/ui/State.svelte';
  import Switch from '#lib/ui/Switch.svelte';
  import { stackPlanOptions, type Stack } from './stack.ts';
  import { setAutoUpdate, updateApp } from './update.ts';

  const t = messages('docker.version', {
    title: 'Version', current: 'This is the newest version that the panel offers.', newer: 'A newer version is available', build: 'New build of {version}', steps: '{from} to {to}', update: 'Update', start: 'Start the stack to update it.', big: 'This is a big step, so it never happens by itself.', failed: 'The automatic update to this version failed. The panel does not try it again by itself.',
    auto: 'Update automatically', autoText: 'Small steps only, after a backup. If the new version does not run, the previous one comes back. New versions arrive with updates of the panel.', noPlan: 'Automatic updates need a backup plan.', makePlan: 'Make a backup plan', hour: 'Around',
  });
  let { stack }: { stack: Stack } = $props();
  const plan = createQuery(() => stackPlanOptions(stack.id));
  const update = $derived(stack.app_update);
  const auto = $derived(stack.auto_update ?? { enabled: false, hour: 5 });
  const mayChange = $derived(allowed('setStackAutoUpdate'));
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
    {#if update && stack.state === 'active' && allowed('updateStackApp')}<button type="button" class="btn btn-sm btn-primary" disabled={busy} onclick={() => run(() => updateApp(stack, update))}><Icon name="download" />{t('update')}</button>{/if}
  {/snippet}
  <div class="grid gap-3 px-4 py-3 text-[13px]">
    {#if update}
      <div class="flex items-start gap-3">
        <div class="min-w-0 flex-1"><p class="font-mono text-xs leading-5 break-all">{update.image}</p><p>{update.from === update.to ? t('build', { version: update.to }) : t('steps', { from: update.from, to: update.to })}</p></div>
        <State state="info" label={t('newer')} />
      </div>
      {#if stack.state !== 'active'}<p class="text-muted">{t('start')}</p>{/if}
      {#if !update.small}<p class="text-muted">{t('big')}</p>{/if}
      {#if update.failed}<Notice type="warning">{t('failed')}</Notice>{/if}
    {:else}<p class="text-muted">{t('current')}</p>{/if}
  </div>
  {#if mayChange}
    <div class="grid gap-3 border-t border-border px-4 py-3 text-[13px]">
      <div class="flex items-start gap-3">
        <div class="min-w-0 flex-1"><p class="font-medium">{t('auto')}</p><p class="text-xs text-muted">{t('autoText')}</p></div>
        <Switch label={t('auto')} checked={auto.enabled} disabled={busy || (!auto.enabled && !plan.data?.enabled)} onchange={(enabled) => void run(() => setAutoUpdate(stack.id, { ...auto, enabled }))} />
      </div>
      {#if plan.isSuccess && !plan.data?.enabled}<p>{t('noPlan')} <a class="link" href="/docker/{stack.id}?tab=backups">{t('makePlan')}</a></p>{/if}
      {#if auto.enabled}
        <Select class="max-w-40" label={t('hour')} bind:value={() => auto.hour, (hour) => void run(() => setAutoUpdate(stack.id, { enabled: true, hour }))} options={Array.from({ length: 24 }, (_, hour) => ({ value: hour, label: clock(hour) }))} />
      {/if}
    </div>
  {/if}
</Section>
