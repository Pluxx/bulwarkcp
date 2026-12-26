<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { allowed, feature } from '#lib/session.svelte.ts';
  import ModuleList from '#lib/features/modules/ModuleList.svelte';
  import { sitesOptions } from '#lib/features/sites/queries.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Section from '#lib/ui/Section.svelte';
  import SubTabs from '#lib/ui/SubTabs.svelte';
  import PackList from './PackList.svelte';
  import PhpExtensions from './PhpExtensions.svelte';
  import { componentGroups, updatesAlone, type Component } from './components.ts';
  import { softwareOptions, systemOptions } from './queries.ts';

  const t = messages('system.components', {
    intro: 'Install only what your sites need. Everything comes from its publisher or from your Linux distribution and is updated with the system. Node.js, Composer and WP-CLI have their own button when a new version is out.', source: 'Source: {source}', installed: 'Installed', install: 'Install', installLabel: 'Install {name}', extensions: 'Extensions', extensionsLabel: 'Extensions of {name}', tabs: 'Kinds of components', version: 'Version {version}', renew: 'Update', renewLabel: 'Update {name}', update: '{version} is available', ended: 'No more security updates', sites: 'Used by one site|Used by {count} sites', unused: 'Not used by any site',
  });
  const groupName = messages('system.components.groups', { php: 'PHP', node: 'Node.js', databases: 'Databases', caches: 'Caches', tools: 'Tools and protection', other: 'More', packages: 'Packages', modules: 'Modules' });
  const query = createQuery(systemOptions);
  const seesAll = allowed('getSoftware'); // others know only the sites they have access to
  const software = createQuery(() => ({ ...softwareOptions(), enabled: seesAll }));
  const sites = createQuery(() => sitesOptions());
  const programOf = (id: string) => software.data?.programs.find((program) => program.id === id.replace(/^(frankenphp).*/, '$1'));
  const sitesWith = (id: string) => sites.data?.filter((site) => `php${site.php_version}` === id).length;
  /** The PHP version whose extensions are open. */
  let php = $state<string>();
  const phpVersion = (id: string) => /^php(\d.*)$/.exec(id)?.[1];
  const install = (component: Component) => attempt(() => startJob(ok(api.POST('/system/components', { body: { component: component.id } })), { log: 'window' }));
</script>

<Load {query} rows={8}>
  {#snippet children(system)}
    {const groups = $derived(componentGroups(system.components, feature))}
    <SubTabs label={t('tabs')} items={[...groups.map(({ group }) => group), ...(allowed('listPacks') ? (['packages'] as const) : []), ...(allowed('listModules') ? (['modules'] as const) : [])].map((id) => ({ id, label: groupName(id) }))}>
      {#snippet children(open)}
        {#if open === 'packages'}<PackList />{:else if open === 'modules'}<ModuleList />{:else}
          {const { group, items } = $derived(groups.find((one) => one.group === open)!)}
          <p class="text-[13px] text-muted">{t('intro')}</p>
          <Section title={groupName(group)}>
            <ul class="divide-y divide-border">
              {#each items as item (item.id)}
                <li class="flex flex-wrap items-center gap-x-3 gap-y-1.5 px-4 py-2">
                  <div class="min-w-0 flex-1 basis-60">
                    <h3 class="text-[13px] font-medium">{item.name}</h3>
                    {#if item.installed}
                      {const program = $derived(programOf(item.id))}
                      {const used = $derived(seesAll && phpVersion(item.id) ? sitesWith(item.id) : undefined)}
                      {#if program || used !== undefined}
                        <p class="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs">
                          {#if program}<span>{t('version', { version: program.installed })}</span>{/if}
                          {#if program?.offered && updatesAlone(item.id)}<span>{t('update', { version: program.offered })}</span>{:else if program?.offered}<a class="link" href="/system/updates">{t('update', { version: program.offered })}</a>{/if}
                          {#if program?.end_of_life}<span class="badge badge-warning"><Icon name="triangle-alert" />{t('ended')}</span>{/if}
                          {#if used !== undefined}<span>{used ? t('sites', { count: used }) : t('unused')}</span>{/if}
                        </p>
                      {/if}
                    {/if}
                    <p class="text-xs text-muted">{item.cost} <span class="text-subtle">{t('source', { source: item.source })}</span></p>
                  </div>
                  {#if item.installed}
                    {#if programOf(item.id)?.offered && updatesAlone(item.id) && allowed('installComponent')}<button type="button" class="btn btn-sm" aria-label={t('renewLabel', { name: item.name })} onclick={() => install(item)}>{t('renew')}</button>{/if}
                    {#if phpVersion(item.id) && allowed('listPhpExtensions')}<button type="button" class="btn btn-sm" aria-label={t('extensionsLabel', { name: item.name })} onclick={() => (php = phpVersion(item.id))}>{t('extensions')}</button>{/if}
                    <span class="flex items-center gap-1 text-xs text-success"><Icon name="check" class="size-3.5" />{t('installed')}</span>
                  {:else if allowed('installComponent')}
                    <button type="button" class="btn btn-sm" aria-label={t('installLabel', { name: item.name })} onclick={() => install(item)}>{t('install')}</button>
                  {/if}
                </li>
              {/each}
            </ul>
          </Section>
        {/if}
      {/snippet}
    </SubTabs>
  {/snippet}
</Load>
{#if php}<PhpExtensions version={php} onclose={() => (php = undefined)} />{/if}
