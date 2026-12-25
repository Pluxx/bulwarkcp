<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import CopyButton from '#lib/ui/CopyButton.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Menu from '#lib/ui/Menu.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import State from '#lib/ui/State.svelte';
  import Tabs from '#lib/ui/Tabs.svelte';
  import { recipesOptions, stackOptions, type Stack } from './stack.ts';
  import StackConsole from './StackConsole.svelte';
  import StackLogs from './StackLogs.svelte';
  import StackOverview from './StackOverview.svelte';
  import StackSettings from './StackSettings.svelte';
  import { stackState } from './words.ts';

  const t = messages('docker.stack', {
    docker: 'Docker', stack: 'Stack', tabs: 'Parts of the stack', overview: 'Overview', logs: 'Logs', console: 'Console', settings: 'Settings', start: 'Start', stop: 'Stop', restart: 'Restart', restartHelp: 'Restarts the containers, and the Docker service of the stack after an update of Docker', more: 'More actions', update: 'Update images', passwords: 'Show passwords', docs: 'Documentation', remove: 'Delete stack', outdated: 'Docker was updated, but this stack still runs the old version. Restart it to switch over.',
    stopTitle: 'Stop {name}?', stopBody: 'Its containers stop and nobody can use it until you start it again. Data stays.', stopAction: 'Stop stack', updateTitle: 'Update the images of {name}?', updateBody: 'Newer images of the same versions are downloaded and the containers start again. That interrupts the service for a moment.', updateAction: 'Update images',
    removeTitle: 'Delete the stack {name}?', removeBody: 'Its containers and the volume {volumes} are deleted with all data. There is no backup of it in the panel.', removeBodyMany: 'Its containers and the volumes {volumes} are deleted with all data. There is no backup of them in the panel.', removeBodyAll: 'Its containers and all its volumes are deleted with all data. There is no backup of them in the panel.', removeAction: 'Delete stack and data',
    secrets: 'Passwords and variables of {name}', noSecrets: 'This stack has no variables.', copy: 'Copy {name}', close: 'Close',
  });
  let { id }: { id: number } = $props();
  const query = createQuery(() => stackOptions(id));
  const recipes = createQuery(() => recipesOptions());
  const stack = $derived(query.data);
  const recipe = $derived(recipes.data?.find((item) => item.id === stack?.recipe));
  const tab = $derived(page.url.searchParams.get('tab') ?? 'overview');
  let secrets = $state.raw<Schemas['EnvInput'][]>();

  const control = (action: Schemas['StackAction']['action']) => attempt(() => startJob(ok(api.POST('/stacks/{id}/action', { params: { path: { id } }, body: { action } })), { log: action === 'update' }));
  async function stop({ name }: Stack) {
    if (await confirmAction({ title: t('stopTitle', { name }), body: t('stopBody'), action: t('stopAction') })) await control('stop');
  }
  async function update({ name }: Stack) {
    if (await confirmAction({ title: t('updateTitle', { name }), body: t('updateBody'), action: t('updateAction') })) await control('update');
  }
  const showSecrets = () => attempt(async () => (secrets = await ok(api.POST('/stacks/{id}/secrets', { params: { path: { id } } }))));
  async function remove({ name, volumes = [] }: Stack) {
    const body = volumes.length ? t(volumes.length === 1 ? 'removeBody' : 'removeBodyMany', { volumes: volumes.join(', ') }) : t('removeBodyAll');
    if (!(await confirmAction({ title: t('removeTitle', { name }), body, action: t('removeAction'), danger: true, typed: name }))) return;
    if (await attempt(() => startJob(ok(api.DELETE('/stacks/{id}', { params: { path: { id } } }))))) await goto('/docker');
  }
  const TABS = ['overview', 'logs', 'console', 'settings'] as const;
  const ICONS = { overview: 'container', logs: 'logs', console: 'terminal', settings: 'sliders' } as const;
  const items = $derived(TABS.filter((item) => item !== 'console' || stack?.console).map((item) => ({ id: item, href: item === 'overview' ? `/docker/${id}` : `/docker/${id}?tab=${item}`, label: t(item), icon: ICONS[item] })));
</script>

<PageHeader title={stack?.name ?? t('stack')} parents={[{ label: t('docker'), href: '/docker' }]}>
  {#snippet extra()}{#if stack}<State state={stack.state} label={stackState(stack.state)} />{/if}{/snippet}
  {#snippet actions()}
    {#if stack && stack.state !== 'deleting'}
      {#if stack.state === 'active'}
        <button type="button" class="btn btn-sm" title={t('restartHelp')} onclick={() => control('restart')}><Icon name="refresh" />{t('restart')}</button>
        <button type="button" class="btn btn-sm" onclick={() => stop(stack)}><Icon name="square" />{t('stop')}</button>
      {:else}
        <button type="button" class="btn btn-sm btn-primary" onclick={() => control('start')}><Icon name="play" />{t('start')}</button>
      {/if}
      <Menu label={t('more')} class="btn btn-sm btn-icon" items={[
        ...(stack.state === 'active' || stack.state === 'stopped' ? [{ label: t('update'), icon: 'download' as const, run: () => void update(stack) }] : []),
        { label: t('passwords'), icon: 'eye', run: () => void showSecrets() },
        { label: t('remove'), icon: 'trash', danger: true, separated: true, run: () => void remove(stack) },
      ]} />
    {/if}
  {/snippet}
  {#snippet tabs()}<Tabs label={t('tabs')} current={tab} {items} />{/snippet}
</PageHeader>
<Page>
  <Load {query}>
    {#snippet children(current)}
      {#if current.restart_needed}<Notice type="warning">{t('outdated')}</Notice>{/if}
      {#if tab === 'logs'}<StackLogs stack={current} />
      {:else if tab === 'console' && current.console}<StackConsole stack={current} />
      {:else if tab === 'settings'}{#if current.recipe && recipes.isPending}<Skeleton />
      {:else}<StackSettings stack={current} app={recipe?.name ?? current.recipe} {recipe} />{/if}
      {:else}<StackOverview stack={current} {recipe} onpasswords={showSecrets} />{/if}
    {/snippet}
  </Load>
</Page>

{#if secrets && stack}
  <Dialog title={t('secrets', { name: stack.name })} onclose={() => (secrets = undefined)}>
    {#if secrets.length}
      <dl class="divide-y divide-border">
        {#each secrets as { name, value } (name)}
          <div class="py-2 first:pt-0"><dt class="font-mono text-xs text-muted">{name}</dt><dd class="flex items-center gap-2"><span class="min-w-0 flex-1 font-mono text-[13px] break-all select-all">{value}</span><CopyButton {value} label={t('copy', { name })} /></dd></div>
        {/each}
      </dl>
    {:else}<p class="text-[13px]">{t('noSecrets')}</p>{/if}
    {#snippet footer()}<button type="button" class="btn" onclick={() => (secrets = undefined)}>{t('close')}</button>{/snippet}
  </Dialog>
{/if}
