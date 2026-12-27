<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { toastError } from '#lib/toast.svelte.ts';
  import { run } from './actions.ts';

  const t = messages('sites.wordpressUpdates', {
    title: 'WordPress', version: 'Version {version}', unknown: 'The panel has not looked at this WordPress yet.', current: 'WordPress, its plugins and themes are up to date.', checked: 'Checked', look: 'Look for updates', plugins: 'Plugins and themes',
    list: 'Waiting updates', core: 'WordPress', plugin: 'Plugin', theme: 'Theme', change: '{from} to {to}',
    all: 'Install all updates', backup: 'If this site has a backup target, a backup is made first.',
    auto: 'Update every day', autoHelp: 'Installs plugins, themes and small releases of WordPress, which close security holes. A new main version waits for you. You get a message if something goes wrong.',
  });
  let { siteId }: { siteId: number } = $props();
  const key = $derived(keys.sites.sub(siteId, 'wordpress'));
  const params = $derived({ params: { path: { site_id: siteId } } });
  const query = createQuery(() => ({ queryKey: key, queryFn: () => ok(api.GET('/sites/{site_id}/wordpress', params)) }));
  const install = (what: Schemas['WordPressInstall']['install']) => run(ok(api.POST('/sites/{site_id}/wordpress/updates', { ...params, body: { install: what } })), { log: what !== 'none' });
  /** Draws the checkbox anew, also when the server refused. */
  let answers = $state(0);
  async function setAuto(auto_update: boolean) {
    await ok(api.PUT('/sites/{site_id}/wordpress', { ...params, body: { auto_update } })).catch(toastError);
    await queryClient.invalidateQueries({ queryKey: key });
    answers++;
  }
</script>

<Section title={t('title')}>
  {#snippet actions()}{#if allowed('listWordPressExtensions')}<a class="link text-[13px]" href="/sites/{siteId}/packages">{t('plugins')}</a>{/if}{#if allowed('updateWordPress')}<button type="button" class="btn btn-ghost" onclick={() => install('none')}>{t('look')}</button>{/if}{/snippet}
  <Load {query}>
    {#snippet children(wordpress)}
      <div class="grid gap-3 p-4 text-[13px]">
        <p>{#if wordpress.checked_at}<span class="font-medium">{t('version', { version: wordpress.version })}</span> <span class="text-muted">· {t('checked')} <Time at={wordpress.checked_at} /></span>{:else}{t('unknown')}{/if}</p>
        {#if wordpress.updates.length}
          <ul class="divide-y divide-border border-y border-border" aria-label={t('list')}>
            {#each wordpress.updates as update (`${update.kind}:${update.name}`)}
              <li class="flex flex-wrap items-baseline gap-x-3 py-1.5"><span class="min-w-0 flex-1 font-medium break-words">{update.name}</span><span class="text-xs text-muted">{t(update.kind)}</span><span class="tabular-nums">{t('change', { from: update.from, to: update.to })}</span></li>
            {/each}
          </ul>
          {#if allowed('updateWordPress')}<div><button type="button" class="btn" onclick={() => install('all')}>{t('all')}</button><p class="help">{t('backup')}</p></div>{/if}
        {:else if wordpress.checked_at}<p>{t('current')}</p>{/if}
        {#key answers}<Checkbox label={t('auto')} help={t('autoHelp')} checked={wordpress.auto_update} disabled={!allowed('setWordPressUpdates')} onchange={setAuto} />{/key}
      </div>
    {/snippet}
  </Load>
</Section>
