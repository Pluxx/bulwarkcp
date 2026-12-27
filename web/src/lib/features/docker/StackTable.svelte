<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import type { Snippet } from 'svelte';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import { recipesOptions, type Stack } from './stack.ts';
  import { memoryText, portName, reach, stackState } from './words.ts';

  const t = messages('docker.table', { label: 'Stacks', filter: 'Filter stacks', name: 'Name', app: 'App', own: 'Own Compose file', state: 'State', ports: 'Ports', none: 'None', more: 'and one more|and {count} more', memory: 'Memory limit', newer: 'Newer images' });
  let { stacks, empty }: { stacks: Stack[]; empty: Snippet } = $props();
  const recipes = createQuery(() => recipesOptions());
  const app = ({ recipe }: Stack) => (recipe ? (recipes.data?.find(({ id }) => id === recipe)?.name ?? recipe) : t('own'));
  const columns: Column<Stack>[] = [
    { key: 'name', label: t('name'), value: (s) => s.name, cell: name },
    { key: 'app', label: t('app'), value: app, from: 'sm' },
    { key: 'state', label: t('state'), value: (s) => s.state, cell: state },
    { key: 'ports', label: t('ports'), value: (s) => s.ports[0]?.port, cell: ports, from: 'md' },
    { key: 'memory', label: t('memory'), value: (s) => s.limits.memory_mb, cell: memory, num: true, from: 'lg' },
  ];
</script>

{#snippet name(stack: Stack)}<a class="link font-medium" href="/docker/{stack.id}">{stack.name}</a>{/snippet}
{#snippet state(stack: Stack)}<State state={stack.state} label={stackState(stack.state)} />{#if stack.newer_images}<span class="mt-0.5 flex items-center gap-1 text-xs text-muted"><Icon name="download" />{t('newer')}</span>{/if}{/snippet}
{#snippet ports(stack: Stack)}
  {#each stack.ports.slice(0, 2) as port, i (i)}<span class="block"><span class="font-mono text-xs">{portName(port)}</span> <span class="text-muted">{reach(port)}</span></span>{:else}<span class="text-muted">{t('none')}</span>{/each}
  {#if stack.ports.length > 2}<span class="text-xs text-muted">{t('more', { count: stack.ports.length - 2 })}</span>{/if}
{/snippet}
{#snippet memory(stack: Stack)}{memoryText(stack.limits.memory_mb)}{/snippet}

<Table label={t('label')} rows={stacks} {columns} key={(s) => s.id} filter={stacks.length > 8 ? t('filter') : undefined} sort={{ key: 'name', down: false }} {empty} />
