<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import type { Snippet } from 'svelte';
  import type { App } from '#lib/features/apps/app.ts';
  import FavouriteButton from '#lib/features/notes/FavouriteButton.svelte';
  import TagFilter from '#lib/features/notes/TagFilter.svelte';
  import TagList from '#lib/features/notes/TagList.svelte';
  import { allTags } from '#lib/features/notes/notes.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { bytes } from '#lib/format.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import { diskTotal } from './disk.ts';
  import { recipesOptions, type Stack } from './stack.ts';
  import { memoryText, portName, reach, stackState } from './words.ts';

  const t = messages('docker.table', { label: 'Stacks', filter: 'Filter stacks', name: 'Name', app: 'App', own: 'Own Compose file', container: 'Container app', state: 'State', ports: 'Ports', none: 'None', more: 'and one more|and {count} more', memory: 'Memory limit', disk: 'Disk use', unmeasured: 'Not measured', newer: 'Newer images', update: 'Update available' });
  let { stacks, apps, empty }: { stacks: Stack[]; apps: App[]; empty: Snippet } = $props();
  const recipes = createQuery(() => recipesOptions());
  const owner = ({ id }: Stack) => apps.find(({ stack_id }) => stack_id === id);
  const app = (stack: Stack) => (owner(stack) ? t('container') : nameOf(stack));
  const nameOf = ({ recipe }: Stack) => (recipe ? (recipes.data?.find(({ id }) => id === recipe)?.name ?? recipe) : t('own'));
  const tags = $derived(allTags(stacks));
  let wanted = $state('');
  const tag = $derived(tags.includes(wanted) ? wanted : '');
  const rows = $derived(tag ? stacks.filter((stack) => stack.tags?.includes(tag)) : stacks);
  const columns: Column<Stack>[] = [
    { key: 'name', label: t('name'), value: (s) => s.name, cell: name },
    { key: 'app', label: t('app'), value: app, cell: appCell, from: 'sm' },
    { key: 'state', label: t('state'), value: (s) => s.state, cell: state },
    { key: 'ports', label: t('ports'), value: (s) => s.ports[0]?.port, cell: ports, from: 'md' },
    { key: 'memory', label: t('memory'), value: (s) => s.limits.memory_mb, cell: memory, num: true, from: 'lg' },
    { key: 'disk', label: t('disk'), value: (s) => (s.disk ? diskTotal(s.disk) : undefined), cell: disk, num: true, from: 'md' },
  ];
</script>

{#snippet name(stack: Stack)}
  <div class="flex items-center gap-1">
    <FavouriteButton kind="stack" id={stack.id} name={stack.name} favourite={stack.favourite} />
    <div class="min-w-0"><a class="link font-medium break-all" href="/docker/{stack.id}">{stack.name}</a><TagList tags={stack.tags} /></div>
  </div>
{/snippet}
{#snippet appCell(stack: Stack)}{const own = $derived(owner(stack))}{#if own}<a class="link" href="/sites/{own.site_id}/app">{t('container')} <span class="sr-only">{own.name}</span></a>{:else}{nameOf(stack)}{/if}{/snippet}
{#snippet state(stack: Stack)}<State state={stack.state} label={stackState(stack.state)} />{#if stack.app_update}<span class="mt-0.5 flex items-center gap-1 text-xs text-muted"><Icon name="download" />{t('update')}</span>{:else if stack.newer_images}<span class="mt-0.5 flex items-center gap-1 text-xs text-muted"><Icon name="download" />{t('newer')}</span>{/if}{/snippet}
{#snippet ports(stack: Stack)}
  {#each stack.ports.slice(0, 2) as port, i (i)}<span class="block"><span class="font-mono text-xs">{portName(port)}</span> <span class="text-muted">{reach(port)}</span></span>{:else}<span class="text-muted">{t('none')}</span>{/each}
  {#if stack.ports.length > 2}<span class="text-xs text-muted">{t('more', { count: stack.ports.length - 2 })}</span>{/if}
{/snippet}
{#snippet memory(stack: Stack)}{memoryText(stack.limits.memory_mb)}{/snippet}
{#snippet disk(stack: Stack)}{#if stack.disk}{bytes(diskTotal(stack.disk))}{:else}<span class="text-muted">{t('unmeasured')}</span>{/if}{/snippet}

{#snippet tools()}<TagFilter {tags} bind:value={() => tag, (value) => (wanted = value)} />{/snippet}

<Table label={t('label')} {rows} step={rows.some(({ tags }) => tags?.length) ? 200 : undefined} pinned={(s) => s.favourite === true} toolbar={tags.length ? tools : undefined} {columns} key={(s) => s.id} filter={stacks.length > 8 ? t('filter') : undefined} sort={{ key: 'name', down: false }} {empty} />
