<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { SvelteSet } from 'svelte/reactivity';
  import { api, ok } from '#lib/api/client.ts';
  import type { FeatureName, Schemas } from '#lib/api/types.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { onEvent } from '#lib/events/index.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { isOver, startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed, refreshSession } from '#lib/session.svelte.ts';
  import { toastError } from '#lib/toast.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import type { IconName } from '#lib/ui/icons.ts';
  import Load from '#lib/ui/Load.svelte';
  import Switch from '#lib/ui/Switch.svelte';

  type Feature = Schemas['Feature'];
  const t = messages('settings.features', {
    intro: 'Everything here is optional. A feature that is off runs nothing and uses no memory.', cost: 'Needs', installs: 'Installs',
    toggle: 'Feature {title}', busy: 'Changing…', offTitle: 'Switch off “{title}”?', offBody: 'Its pages disappear and its services stop. Data and installed packages stay, so you can switch it on again.',
    offStacks: '{count} running stack stops now, with all its containers. Nobody can reach it until you switch Docker on again; then it starts by itself. Data stays.|{count} running stacks stop now, with all their containers. Nobody can reach them until you switch Docker on again; then they start by themselves. Data stays.',
    offNoStacks: 'No stack is running. Docker’s background processes end. Your stacks and their data stay.',
    offDatabases: 'The database servers and LDB stop, and stay off after a restart of the server. This works only when no database is left.',
    off: 'Switch off', onlyOwner: 'Only an owner can switch features on or off.',
  });
  const ICONS: Record<FeatureName, IconName> = { docker: 'container', databases: 'database', traffic: 'chart', uptime: 'timer', terminal: 'terminal', ssh: 'key', assistant: 'sparkles', agents: 'bot', cloud: 'archive' };
  const query = createQuery(() => ({ queryKey: keys.features, queryFn: () => ok(api.GET('/features')) }));
  /** Features with a running job. */
  const changing = new SvelteSet<FeatureName>();
  const jobs = new Map<number, FeatureName>();
  /** Jobs that ended, because a quick one can be over before the answer with its id is here. */
  const ended = new Set<number>();

  $effect(() =>
    onEvent('job', ({ data }) => {
      if (data.kind !== 'feature.set' || !isOver(data.state)) return;
      ended.add(data.id);
      finish(data.id);
    }),
  );

  function finish(id: number) {
    const name = jobs.get(id);
    if (!name || !ended.has(id)) return;
    jobs.delete(id);
    void Promise.all([refreshSession(), queryClient.invalidateQueries({ queryKey: keys.features })]).finally(() => changing.delete(name));
  }

  /** Says what will stop. */
  async function consequences(name: FeatureName): Promise<string> {
    if (name === 'databases') return t('offDatabases');
    if (name !== 'docker') return t('offBody');
    const count = (await ok(api.GET('/stacks'))).filter((stack) => stack.state === 'active').length;
    return count ? t('offStacks', { count }) : t('offNoStacks');
  }

  async function change({ name, title }: Feature, enabled: boolean) {
    try {
      if (!enabled && !(await confirmAction({ title: t('offTitle', { title }), body: await consequences(name), action: t('off'), danger: true }))) return;
      changing.add(name);
      const id = await startJob(ok(api.PUT('/features/{name}', { params: { path: { name } }, body: { enabled } })));
      jobs.set(id, name);
      finish(id);
    } catch (error) {
      changing.delete(name);
      toastError(error);
    }
  }
</script>

<div class="max-w-4xl">
  <p class="mb-3 text-[13px] text-muted">{t('intro')} {#if !allowed('setFeature')}{t('onlyOwner')}{/if}</p>
  <div class="card">
    <Load {query} rows={6}>
      {#snippet children(features)}
        <ul class="divide-y divide-border">
          {#each features as item (item.name)}
            <li class="flex items-start gap-3 px-4 py-3">
              <Icon name={ICONS[item.name]} class="mt-0.5 {item.enabled ? 'text-accent' : 'text-muted'}" />
              <div class="min-w-0 flex-1">
                <h2 class="text-[15px] font-semibold">{item.title}</h2>
                <p class="text-[13px] text-muted">{item.summary}</p>
                <dl class="mt-1.5 grid grid-cols-[auto_1fr] gap-x-3 gap-y-0.5 text-xs">
                  <dt class="text-subtle">{t('cost')}</dt><dd>{item.cost}</dd>
                  {#if item.needs.length}<dt class="text-subtle">{t('installs')}</dt><dd>{item.needs.join(', ')}</dd>{/if}
                </dl>
              </div>
              {#if changing.has(item.name)}
                <span class="flex min-h-6 items-center gap-1.5 text-[13px] text-muted" role="status"><Icon name="loader" class="spin" />{t('busy')}</span>
              {:else}
                <Switch label={t('toggle', { title: item.title })} checked={item.enabled} disabled={!allowed('setFeature')} onchange={(enabled) => change(item, enabled)} />
              {/if}
            </li>
          {/each}
        </ul>
      {/snippet}
    </Load>
  </div>
</div>
