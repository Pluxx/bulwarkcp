<script lang="ts">
  import { bytes, duration } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { consoleName, type Console, type Tool, type Workspace } from './queries.ts';
  import { readScreen } from './screen.ts';
  import UsageMeters from './UsageMeters.svelte';

  const t = messages('coding.box', { open: 'Open {name} in {workspace}', runs: 'Running for {time}', soon: 'The picture comes in a moment.' });
  type Props = { console: Console; workspace: Workspace; tools: Tool[]; /** What it showed within the last minute. */ text?: string; /** In seconds. */ now: number };
  let { console, workspace, tools, text, now }: Props = $props();
  const name = $derived(consoleName(tools, console));
  const screen = $derived(text ? readScreen(text) : undefined);
</script>

<li class="card relative grid content-start overflow-hidden">
  <div class="flex items-baseline gap-2 px-3 py-2 text-[13px]">
    <a class="link min-w-0 truncate after:absolute after:inset-0" href="/coding/{workspace.id}?console={console.id}" aria-label={t('open', { name, workspace: workspace.name })}>{name}</a>
    <span class="ms-auto shrink-0 text-xs text-muted">{workspace.name}</span>
  </div>
  <div class="screen" aria-hidden="true">
    {#if screen}<pre style:font-size="min(12px, calc(100cqw / {screen.columns * 0.61}))">{#each screen.pieces as piece, i (i)}<span style:color={piece.colour} style:background-color={piece.back} style:font-weight={piece.bold ? 700 : undefined}>{piece.text}</span>{/each}</pre>
    {:else}<p class="p-3 text-xs">{t('soon')}</p>{/if}
  </div>
  <div class="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2 text-xs text-muted tabular-nums">
    {#if console.started_at}<span>{t('runs', { time: duration(now - console.started_at) })}</span>{/if}
    <span>{bytes(console.memory_mb * 1024 ** 2)}</span>
    <UsageMeters usage={console.usage} />
  </div>
</li>

<style>
  .screen {
    container-type: inline-size;
    display: flex;
    flex-direction: column;
    justify-content: flex-end;
    aspect-ratio: 16 / 9;
    overflow: hidden;
    background: #16181d;
    color: #dcdfe4;
  }
  pre {
    margin-bottom: auto; /* a short screen begins at the top, a long one ends at the bottom */
    padding: 0.5em;
    font-family: 'JetBrains Mono', var(--o-font-mono);
    line-height: 1.25;
    white-space: pre;
  }
</style>
