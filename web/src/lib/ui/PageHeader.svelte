<script lang="ts" module>
  export type Crumb = { label: string; href?: string };
  /** Where the person is, in words; the assistant gets it as context. */
  export const place = $state({ path: '' });
</script>

<script lang="ts">
  import type { Snippet } from 'svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { session } from '#lib/session.svelte.ts';
  import Icon from './Icon.svelte';

  type Props = {
    title: string;
    /** Pages above this one, for the breadcrumb: `[{ label: 'Sites', href: '/sites' }]` */
    parents?: Crumb[];
    count?: number;
    /** Follows the title in the name of the browser tab only. */
    note?: string;
    /** Badges next to the title. */
    extra?: Snippet;
    actions?: Snippet;
    /** A <Tabs> row; it sits on the rule below the title. */
    tabs?: Snippet;
  };
  let { title, parents = [], count, note, extra, actions, tabs }: Props = $props();

  $effect.pre(() => {
    place.path = [...parents.map(({ label }) => label), title].join(', ');
  });
  const t = messages('ui.header', { path: 'Breadcrumb' });
</script>

<svelte:head><title>{title}{note ? ` · ${note}` : ''} · {session.hostname}</title></svelte:head>

<header class={tabs ? 'border-b border-border' : ''}>
  {#if parents.length}
    <nav class="view px-4 pt-5 sm:px-6" aria-label={t('path')}>
      <ol class="flex flex-wrap items-center gap-1 text-[13px]">
        {#each parents as crumb, i (crumb.label)}
          <li class="flex min-w-0 items-center gap-1 text-muted"><Icon name={i ? 'chevron-right' : 'chevron-left'} class="size-3.5 text-subtle" /><a href={crumb.href} class="block max-w-60 truncate rounded-sm py-1 pointer-coarse:py-[11px] hover:text-fg hover:underline">{crumb.label}</a></li>
        {/each}
      </ol>
    </nav>
  {/if}
  <div class="view flex flex-wrap items-center gap-x-3 gap-y-2 px-4 sm:px-6 {parents.length ? 'pt-0.5' : 'pt-6'} {tabs ? 'pb-2' : 'pb-1'}">
    <h1 class="min-w-0 truncate text-[22px] leading-8 font-semibold tracking-[-0.022em]">{title}</h1>
    {#if count !== undefined}<span class="text-[15px] text-subtle tabular-nums">{count}</span>{/if}
    {@render extra?.()}
    {#if actions}<div class="ms-auto flex flex-wrap items-center gap-2">{@render actions()}</div>{/if}
  </div>
  {#if tabs}<div class="view">{@render tabs()}</div>{/if}
</header>
