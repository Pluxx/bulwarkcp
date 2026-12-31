<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { messages } from '#lib/i18n/index.ts';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import BoardSettings from './board/BoardSettings.svelte';
  import Helpers from './Helpers.svelte';
  import Instructions from './Instructions.svelte';
  import { codingOptions } from './queries.ts';
  import Reviewer from './Reviewer.svelte';
  import Variables from './Variables.svelte';

  const t = messages('coding.shared', { coding: 'Agents', title: 'Workspace settings' });
  let { id }: { id: number } = $props();
  const coding = createQuery(() => codingOptions());
  const workspace = $derived(coding.data?.workspaces.find((one) => one.id === id));
</script>

<PageHeader title={t('title')} parents={[{ label: t('coding'), href: '/coding' }, ...(workspace ? [{ label: workspace.name, href: `/coding/${id}` }] : [])]} />
<Page>
  <BoardSettings workspace={id} />
  <Reviewer workspace={id} />
  <Helpers workspace={id} />
  <Instructions workspace={id} />
  <Variables workspace={id} />
</Page>
