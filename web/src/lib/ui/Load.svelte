<script lang="ts" generics="T">
  import type { CreateQueryResult } from '@tanstack/svelte-query';
  import type { Snippet } from 'svelte';
  import ErrorState from './ErrorState.svelte';
  import Skeleton from './Skeleton.svelte';

  /** Loading, error and data of a query: `<Load {query}>{#snippet children(sites)}…{/snippet}</Load>`. Old data stays visible while it refreshes. */
  let { query, rows = 5, loading, children }: { query: CreateQueryResult<T>; rows?: number; loading?: Snippet; children: Snippet<[T]> } = $props();
</script>

{#if query.data !== undefined}
  {@render children(query.data)}
{:else if query.isError}
  <ErrorState error={query.error} retry={() => query.refetch()} />
{:else if loading}
  {@render loading()}
{:else}
  <Skeleton {rows} />
{/if}
