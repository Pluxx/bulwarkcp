<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import { allowed, isCustomer } from '#lib/session.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { clearPageCache } from '../actions.ts';
  import type { Site } from '../site.ts';
  import { RANGES, switchPageCache, type SettingsDraft } from './form.ts';
  import LinesField from './LinesField.svelte';

  type Props = { site: Site; draft: SettingsDraft; error: (field: string) => string | undefined };
  let { site, draft = $bindable(), error }: Props = $props();
  const t = messages('sites.speed', {
    title: 'When nobody visits', text: 'What PHP does on a quiet site', save: 'Save memory (default)', saveText: 'PHP stops after a few quiet minutes. The first page after that takes about half a second longer.',
    fast: 'Fast', fastText: 'PHP stays ready, so that first page comes at once. Takes about 35 MB of memory for this site all the time.', busy: 'A busy site does not get faster with this: its PHP is running anyway.',
    cache: 'Page cache', cacheText: 'Ready-made pages for visitors who are not signed in', cacheOn: 'Keep finished pages', cacheHelp: 'Visitors who are not signed in then get them without the site’s code running. Takes disk space and about 2 MB of memory.',
    differs: 'A page that differs by visitor, for example by language or device, has to say so itself with the header Vary or Cache-Control. If it does not, exclude its path.',
    seconds: 'Keep pages for (seconds)', secondsHelp: '300 is five minutes. If the site itself names a time for a page, that one counts.', disk: 'At most on disk (MB)', diskHelp: 'Counts towards the storage of a customer.', diskOwn: 'Counts towards your storage.',
    exclude: 'Never keep these paths', excludeHelp: 'One per line, e.g. /members, with everything below it. “/” means only the home page. Sign-in, basket and admin pages of common systems are left out already.',
    stale: 'Deploys, restores and changes in the panel clear the cache by themselves. After a change by SFTP or in the database, visitors see the old pages until their time is over or you clear the cache. Clear it, too, when a page has become private: visitors may otherwise see the old one for up to 5 minutes after its time.', clear: 'Clear cache',
    on: 'The page cache is in use.', offline: 'The page cache is paused while the site is offline or in maintenance. It starts again by itself.',
    password: 'The page cache is paused because visitors need a password. Remove the logins under “{tab}” to use it.', ip_list: 'The page cache is paused because the site allows or blocks certain addresses. Empty both lists under “{tab}” to use it.',
    snippet: 'The page cache is paused because the site’s own nginx rules allow or block visitors, or use a variable that differs by visitor. Remove those lines to use it.', snippetOwn: 'The page cache is paused because of nginx rules that your administrator set for this site. Ask there to change them.',
    access: 'Access',
  });
  const PROFILES = [['save_memory', 'save', 'saveText'], ['fast', 'fast', 'fastText']] as const;
  const customer = isCustomer();
  const cache = $derived(draft.page_cache);
  const saved = $derived(site.config.page_cache?.enabled);
  const state = $derived(saved && cache?.enabled ? site.page_cache_state : undefined);
</script>

{#if draft.kind === 'php'}
  <Section title={t('title')} text={t('text')}>
    <fieldset class="grid gap-2 p-4">
      <legend class="sr-only">{t('title')}</legend>
      <div class="grid gap-2 sm:grid-cols-2">
        {#each PROFILES as [id, name, text] (id)}
          <label class="choice">
            <input type="radio" class="checkbox mt-0.5" name="performance" value={id} checked={(draft.performance ?? 'save_memory') === id} onchange={() => (draft.performance = id)} aria-describedby="performance-{id}" />
            <span class="min-w-0 flex-1"><span class="block text-[13px] font-medium">{t(name)}</span><span id="performance-{id}" class="help mt-0 block">{t(text)}</span></span>
          </label>
        {/each}
      </div>
      {#if error('performance')}<p class="text-xs text-danger" role="alert">{error('performance')}</p>{/if}
      <p class="text-xs text-muted">{t('busy')}</p>
    </fieldset>
  </Section>
{/if}

<Section title={t('cache')} text={t('cacheText')}>
  {#snippet actions()}{#if saved && allowed('clearPageCache')}<button type="button" class="btn btn-sm" onclick={() => clearPageCache(site.id)}><Icon name="rotate-ccw" />{t('clear')}</button>{/if}{/snippet}
  <div class="grid gap-4 p-4">
    {#if state === 'on'}<p class="flex items-center gap-1.5 text-[13px]"><Icon name="circle-check" class="text-success" />{t('on')}</p>
    {:else if state}<Notice type="warning">{t(state === 'snippet' && customer ? 'snippetOwn' : state, { tab: t('access') })}</Notice>{/if}
    <Checkbox label={t('cacheOn')} help={t('cacheHelp')} bind:checked={() => cache?.enabled ?? false, (on) => (draft.page_cache = switchPageCache(on, site.config))} />
    {#if error('page_cache')}<p class="text-xs text-danger" role="alert">{error('page_cache')}</p>{/if}
    {#if cache?.enabled}
      <div class="ms-6 grid gap-4">
        <p class="text-[13px]">{t('differs')}</p>
        <div class="grid gap-4 sm:grid-cols-2">
          <TextField label={t('seconds')} help={t('secondsHelp')} type="number" step="1" min={RANGES['page_cache.seconds'][0]} max={RANGES['page_cache.seconds'][1]} inputmode="numeric" bind:value={() => cache.seconds, (value) => (cache.seconds = value as number)} error={error('page_cache.seconds')} />
          <TextField label={t('disk')} help={t(customer ? 'diskOwn' : 'diskHelp')} type="number" step="1" min={RANGES['page_cache.disk_mb'][0]} max={RANGES['page_cache.disk_mb'][1]} inputmode="numeric" bind:value={() => cache.disk_mb, (value) => (cache.disk_mb = value as number)} error={error('page_cache.disk_mb')} />
        </div>
        <LinesField label={t('exclude')} help={t('excludeHelp')} bind:value={cache.exclude} error={error('page_cache.exclude')} />
        <p class="text-xs text-muted">{t('stale')}</p>
      </div>
    {/if}
  </div>
</Section>
