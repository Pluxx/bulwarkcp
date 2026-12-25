<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { messages } from '#lib/i18n/index.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import type { IconName } from '#lib/ui/icons.ts';
  import Load from '#lib/ui/Load.svelte';
  import { filterRows } from '#lib/ui/rows.ts';
  import { recipeIcon, recipesOptions, type Recipe } from './stack.ts';
  import { memoryText } from './words.ts';

  const t = messages('docker.catalog', { search: 'Search apps', game: 'Game servers', web: 'Web apps', tool: 'Tools', own: 'Your own', compose: 'Compose file', composeText: 'Bring your own services. The panel checks the file before it runs.', memory: '{size} memory', none: 'No app matches', noneText: 'You can run anything else with your own Compose file.' });
  const query = createQuery(() => recipesOptions());
  const CATEGORIES = ['game', 'web', 'tool'] as const satisfies Recipe['category'][];
  let search = $state('');
</script>

{#snippet entry(href: string, icon: IconName, title: string, text: string, hint: string)}
  <li class="flex">
    <a {href} class="card flex w-full items-start gap-3 p-3 transition-colors hover:border-border-strong">
      <span class="flex size-9 shrink-0 items-center justify-center rounded-md border border-border"><Icon name={icon} class="size-5 text-muted" /></span>
      <span class="min-w-0"><span class="block text-[13px] font-semibold">{title}</span><span class="block text-xs text-muted">{text}</span>{#if hint}<span class="mt-1 block text-xs text-subtle">{hint}</span>{/if}</span>
    </a>
  </li>
{/snippet}

<Load {query} rows={8}>
  {#snippet children(recipes)}
    {const found = $derived(filterRows(recipes, (recipe) => [recipe.name, recipe.description, t(recipe.category)], search))}
    <input type="search" class="input max-w-sm" placeholder={t('search')} aria-label={t('search')} bind:value={search} />
    {#each CATEGORIES as category (category)}
      {const apps = $derived(found.filter((recipe) => recipe.category === category))}
      {#if apps.length}
        <section aria-labelledby="category-{category}">
          <h2 id="category-{category}" class="mb-2 text-[15px] font-semibold">{t(category)}</h2>
          <ul class="grid gap-2 sm:grid-cols-2 xl:grid-cols-3">
            {#each apps as app (app.id)}{@render entry(`/docker/new?app=${app.id}`, recipeIcon(app), app.name, app.description, t('memory', { size: memoryText(app.limits.memory_mb) }))}{/each}
          </ul>
        </section>
      {/if}
    {/each}
    {#if !found.length}<div class="card"><EmptyState icon="search" title={t('none')} text={t('noneText')} /></div>{/if}
    <section aria-labelledby="category-own">
      <h2 id="category-own" class="mb-2 text-[15px] font-semibold">{t('own')}</h2>
      <ul class="grid gap-2 sm:grid-cols-2 xl:grid-cols-3">{@render entry('/docker/new?app=compose', 'file-code', t('compose'), t('composeText'), '')}</ul>
    </section>
  {/snippet}
</Load>
