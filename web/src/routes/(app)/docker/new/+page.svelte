<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { page } from '$app/state';
  import Catalog from '#lib/features/docker/Catalog.svelte';
  import CreateStack from '#lib/features/docker/CreateStack.svelte';
  import { recipesOptions, stacksOptions } from '#lib/features/docker/stack.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Load from '#lib/ui/Load.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';

  const t = messages('docker.new', { docker: 'Docker', choose: 'Choose an app', compose: 'Own Compose file' });
  const app = $derived(page.url.searchParams.get('app'));
  const recipes = createQuery(() => recipesOptions());
  const stacks = createQuery(() => stacksOptions());
  const recipe = $derived(recipes.data?.find(({ id }) => id === app));
  const own = $derived(app === 'compose');
  const docker = { label: t('docker'), href: '/docker' };
  /** An unknown app shows the catalog. */
  const chosen = $derived(Boolean(own || recipe));
</script>

<PageHeader title={own ? t('compose') : (recipe?.name ?? t('choose'))} parents={chosen ? [docker, { label: t('choose'), href: '/docker/new' }] : [docker]} />
<Page>
  {#if chosen}
    <Load query={stacks}>
      {#snippet children(list)}{#key app}<CreateStack {recipe} taken={list.map(({ name }) => name)} />{/key}{/snippet}
    </Load>
  {:else}<Catalog />{/if}
</Page>
