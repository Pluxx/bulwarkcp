<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { SvelteSet } from 'svelte/reactivity';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { aiSettingsOptions } from '#lib/features/assistant/queries.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { jobOver, startJob } from '#lib/jobs.svelte.ts';
  import { queryClient } from '#lib/query.ts';
  import { feature } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Section from '#lib/ui/Section.svelte';
  import State from '#lib/ui/State.svelte';
  import RemovePack from './RemovePack.svelte';
  import { packsOptions } from './queries.ts';

  type Pack = Schemas['Pack'];
  const t = messages('system.packs', {
    title: 'Packages', text: 'Optional parts of BulwarkCP from its own signed repository. They have updates of their own. Without a package nothing of it is on the server.',
    ready: 'Ready', missing: 'Not installed', unfit: 'Doesn’t fit', broken: 'Doesn’t work', unfitText: 'It doesn’t fit this version of the panel. Everything that needs it is paused until you update it.', brokenText: 'It doesn’t answer as it should. Everything that needs it is paused until you install it again.',
    version: 'Version {version}', available: 'Version {version} is available', install: 'Install', installLabel: 'Install {name}', update: 'Update', updateLabel: 'Update {name}', again: 'Install again', againLabel: 'Install again: {name}', remove: 'Remove', removeLabel: 'Remove {name}', busy: 'Working…',
    left: 'API keys or settings of it are still stored. They are used again once it is installed.', removeLeft: 'Delete them', removeLeftLabel: 'Delete the stored keys and settings of {name}', assistant: 'Assistant settings', logcheck: 'Log check settings', features: 'Switch on features',
  });
  const LOOK = { ready: 'active', missing: 'none', unfit: 'warning', broken: 'failed' } as const;
  const query = createQuery(packsOptions);
  /** Keys can be stored without the package: from before it existed, or when a removal ended halfway. */
  const settings = createQuery(aiSettingsOptions);
  const left = $derived(Boolean(settings.data?.providers.length));
  /** Where it is put to use. */
  const next = $derived(feature('assistant') ? (['assistant', '/agents/settings'] as const) : feature('logcheck') ? (['logcheck', '/monitoring/log-check?tab=settings'] as const) : (['features', '/settings/features'] as const));
  let removing = $state.raw<Pack>();
  const working = new SvelteSet<string>();

  async function run(name: string, call: () => Promise<Schemas['JobRef']>, log: true | 'window' = true) {
    if (working.has(name)) return;
    working.add(name);
    await attempt(async () => {
      await jobOver(await startJob(call(), { log }));
      await Promise.all([packsOptions().queryKey, aiSettingsOptions().queryKey].map((queryKey) => queryClient.invalidateQueries({ queryKey })));
    });
    working.delete(name);
  }
  const install = ({ name }: Pack) => run(name, () => ok(api.PUT('/packs/{name}', { params: { path: { name: name as 'llm' } } })), 'window');
  function confirmed(conversations: boolean) {
    const pack = removing!;
    removing = undefined;
    void remove(pack, conversations);
  }
  const remove = ({ name }: Pack, conversations: boolean) => run(name, () => ok(api.DELETE('/packs/{name}', { params: { path: { name: name as 'llm' }, query: { conversations } } })));
</script>

{#snippet button(pack: Pack, word: 'install' | 'update' | 'again', filled = false)}
  <button type="button" class="btn btn-sm {filled ? 'btn-primary' : ''}" aria-label={t(`${word}Label`, { name: pack.title })} onclick={() => install(pack)}>{t(word)}</button>
{/snippet}

<Section title={t('title')} text={t('text')}>
  <Load {query} rows={2}>
    {#snippet children(packs)}
      <ul class="divide-y divide-border border-t border-border">
        {#each packs as pack (pack.name)}
          <li class="flex flex-wrap items-start gap-x-4 gap-y-3 px-4 py-3.5">
            <Icon name="package" class="mt-0.5 text-muted" />
            <div class="grid min-w-0 flex-1 basis-60 gap-1">
              <h3 class="text-[13px] font-semibold">{pack.title}</h3>
              <p class="max-w-prose text-[13px]">{pack.summary}</p>
              <p class="text-xs text-muted">{pack.cost}</p>
              <p class="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs">
                <State state={LOOK[pack.state]} label={t(pack.state)} />
                {#if pack.version}<span>{t('version', { version: pack.version })}</span>{/if}
                {#if pack.version && pack.available_version}<span class="badge badge-info"><Icon name="arrow-up" />{t('available', { version: pack.available_version })}</span>{/if}
              </p>
              {#if pack.state === 'unfit'}<p class="max-w-prose text-[13px]">{t('unfitText')}</p>{:else if pack.state === 'broken'}<p class="max-w-prose text-[13px]">{t('brokenText')}</p>{/if}
              {#if pack.state === 'missing' && left}<p class="max-w-prose text-[13px]">{t('left')} {#if !working.has(pack.name)}<button type="button" class="link" aria-label={t('removeLeftLabel', { name: pack.title })} onclick={() => (removing = pack)}>{t('removeLeft')}</button>{/if}</p>{/if}
            </div>
            <div class="flex flex-wrap items-center gap-2">
              {#if working.has(pack.name)}
                <span class="flex min-h-7 items-center gap-1.5 text-[13px] text-muted" role="status"><Icon name="loader" class="spin" />{t('busy')}</span>
              {:else}
                {#if pack.state === 'missing'}{@render button(pack, 'install', true)}
                {:else if pack.state === 'unfit' || pack.available_version}{@render button(pack, 'update', true)}
                {:else if pack.state === 'broken'}{@render button(pack, 'again', true)}{/if}
                {#if pack.state === 'ready'}<a class="btn btn-sm" href={next[1]}>{t(next[0])}</a>{/if}
                {#if pack.state !== 'missing'}<button type="button" class="btn btn-sm btn-danger" aria-label={t('removeLabel', { name: pack.title })} onclick={() => (removing = pack)}>{t('remove')}</button>{/if}
              {/if}
            </div>
          </li>
        {/each}
      </ul>
    {/snippet}
  </Load>
</Section>
{#if removing}<RemovePack pack={removing} onclose={() => (removing = undefined)} onremove={confirmed} />{/if}
