<script lang="ts">
  import { maskEmails } from '#lib/mask.ts';
  import { createQuery } from '@tanstack/svelte-query';
  import { SvelteSet } from 'svelte/reactivity';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { recipesOptions } from '#lib/features/docker/stack.ts';
  import { date } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { jobOver, startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Section from '#lib/ui/Section.svelte';
  import AddModule from './AddModule.svelte';
  import { modulesOptions, type Module } from './module.ts';

  const t = messages('modules.list', {
    title: 'Modules', about: 'Scripts that give stacks of an app a page of their own, for example for the mods of a Minecraft server. They run locked in, and only while somebody uses them or a stack needs their work every minute.', add: 'Add module', none: 'No modules yet', noneText: 'Add the file of a module. Its page then appears at the stacks of the apps it is for.', noneAsk: 'An owner can add one.',
    version: 'Version {version}', author: 'Author', hosts: 'Reaches', apps: 'For', added: 'Added', noHosts: 'No other server', background: 'On its own', everyMinute: 'Every minute, for stacks where that is switched on', used: 'Used by one stack|Used by {count} stacks', unused: 'Not used by any stack', busy: 'Working…',
    update: 'Update', updateLabel: 'Update {name}', back: 'Back to {version}', backLabel: 'Back to {version}: {name}', remove: 'Remove', removeLabel: 'Remove {name}',
    backTitle: 'Go back to version {version} of {name}?', backBody: 'It replaces the current version. What the module has set in stacks stays as it is.', backAction: 'Go back', removeTitle: 'Remove the module {name}?', removeBody: 'Its page disappears from the stacks. What it has set there stays, for example installed mods.', removeAction: 'Remove module',
  });
  const query = createQuery(modulesOptions);
  const recipes = createQuery(() => ({ ...recipesOptions(), enabled: allowed('listRecipes') }));
  const appName = (id: string) => recipes.data?.find((recipe) => recipe.id === id)?.name ?? id;
  const manages = allowed('addModule');
  let adding = $state.raw<{ update?: Module }>();
  const working = new SvelteSet<string>();

  async function run(name: string, job: Promise<number>) {
    working.add(name);
    await jobOver(await job);
    await Promise.all([keys.system.modules, keys.stacks.all].map((queryKey) => queryClient.invalidateQueries({ queryKey })));
  }
  const change = async (name: string, call: () => Promise<Schemas['JobRef']>) => {
    await attempt(() => run(name, startJob(call())));
    working.delete(name);
  };
  async function goBack({ header: { name, title }, previous_version: version }: Module) {
    if (await confirmAction({ title: t('backTitle', { version, name: title }), body: t('backBody'), action: t('backAction') })) await change(name, () => ok(api.POST('/modules/{module}/back', { params: { path: { module: name } } })));
  }
  async function remove({ header: { name, title } }: Module) {
    if (await confirmAction({ title: t('removeTitle', { name: title }), body: t('removeBody'), action: t('removeAction'), danger: true })) await change(name, () => ok(api.DELETE('/modules/{module}', { params: { path: { module: name } } })));
  }
  function added(name: string, id: number) {
    adding = undefined;
    void run(name, Promise.resolve(id)).finally(() => working.delete(name));
  }
</script>

{#snippet addButton()}<button type="button" class="btn btn-sm btn-primary" onclick={() => (adding = {})}><Icon name="plus" />{t('add')}</button>{/snippet}

<Section title={t('title')} text={t('about')} actions={manages && query.data?.length ? addButton : undefined}>
  <Load {query} rows={2}>
    {#snippet children(modules)}
      {#if modules.length}
        <ul class="divide-y divide-border border-t border-border">
          {#each modules as module (module.header.name)}
            {const { header } = $derived(module)}
            <li class="flex flex-wrap items-start gap-x-4 gap-y-3 px-4 py-3.5">
              <Icon name="puzzle" class="mt-0.5 text-muted" />
              <div class="grid min-w-0 flex-1 basis-60 gap-1 [overflow-wrap:anywhere]">
                <h3 class="text-[13px] font-semibold">{header.title}</h3>
                <p class="max-w-prose text-[13px]">{header.summary}</p>
                <p class="flex flex-wrap gap-x-3 gap-y-1 text-xs"><span>{t('version', { version: header.version })}</span><span>{module.stacks ? t('used', { count: module.stacks }) : t('unused')}</span></p>
                <dl class="mt-1 grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-0.5 text-xs">
                  <dt class="text-muted">{t('author')}</dt><dd>{maskEmails(header.author)}</dd>
                  <dt class="text-muted">{t('apps')}</dt><dd>{header.recipes.map(appName).join(', ')}</dd>
                  <dt class="text-muted">{t('hosts')}</dt><dd class={header.hosts.length ? 'font-mono' : ''}>{header.hosts.join(', ') || t('noHosts')}</dd>
                  {#if header.background}<dt class="text-muted">{t('background')}</dt><dd>{t('everyMinute')}</dd>{/if}
                  <dt class="text-muted">{t('added')}</dt><dd>{date(module.added_at)}</dd>
                </dl>
              </div>
              {#if manages}
                <div class="flex flex-wrap items-center gap-2">
                  {#if working.has(header.name)}
                    <span class="flex min-h-7 items-center gap-1.5 text-[13px] text-muted" role="status"><Icon name="loader" class="spin" />{t('busy')}</span>
                  {:else}
                    <button type="button" class="btn btn-sm" aria-label={t('updateLabel', { name: header.title })} onclick={() => (adding = { update: module })}>{t('update')}</button>
                    {#if module.previous_version}<button type="button" class="btn btn-sm" aria-label={t('backLabel', { version: module.previous_version, name: header.title })} onclick={() => goBack(module)}>{t('back', { version: module.previous_version })}</button>{/if}
                    <button type="button" class="btn btn-sm btn-danger" aria-label={t('removeLabel', { name: header.title })} onclick={() => remove(module)}>{t('remove')}</button>
                  {/if}
                </div>
              {/if}
            </li>
          {/each}
        </ul>
      {:else}
        <EmptyState icon="puzzle" heading="h3" title={t('none')} text={manages ? t('noneText') : t('noneAsk')}>{#if manages}{@render addButton()}{/if}</EmptyState>
      {/if}
    {/snippet}
  </Load>
</Section>
{#if adding}<AddModule modules={query.data ?? []} update={adding.update} {appName} onclose={() => (adding = undefined)} onadded={added} />{/if}
