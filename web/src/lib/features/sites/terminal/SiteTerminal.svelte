<script lang="ts">
  import { untrack } from 'svelte';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirm, type Choice } from '#lib/confirm.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import { guardLeave } from '../leave.ts';
  import { siteLine } from './connection.ts';
  import { refreshKept, wanted } from './kept.svelte.ts';
  import TerminalPanel from './TerminalPanel.svelte';

  const t = messages('sites.terminal', {
    title: 'Terminal', text: 'A command line in the folder of this site. It runs as the site’s own user, never as root, and sees no other site.', suspended: 'The site is suspended. Resume it to open a terminal.', open: 'Open terminal', label: 'Terminal of {site}', leaveTitle: 'Close the terminal?', keepText: 'It can go on in the background, where you find it at the top right until you sign out. Ending it stops every program in it.', keep: 'Keep running', end: 'End terminal', kept: 'The terminal goes on in the background. You find it at the top right.',
  });
  let { site }: { site: Pick<Schemas['SiteSummary'], 'id' | 'domain' | 'state'> } = $props();
  /** The terminal on this page; `id` is there when it was put aside before. */
  let shown = $state.raw<{ id?: string }>();
  let phase = $state<'opening' | 'open' | 'closed'>('opening');
  let panel = $state<TerminalPanel>();
  const open = $derived(shown !== undefined && phase === 'open');
  const line = $derived(siteLine(site.id));

  const question = () => ({ title: t('leaveTitle'), body: t('keepText'), action: t('keep'), other: t('end'), danger: false });
  guardLeave(() => (open ? t('keepText') : undefined), question(), settle);
  /** True when the page is free: the shell was put aside or may end. */
  async function settle(choice: Choice): Promise<boolean> {
    if (!choice) return false;
    if (choice === 'other' || !panel) return true;
    if (!(await attempt(async () => panel!.putAside()))) return false;
    toast(t('kept'), { type: 'success' });
    void refreshKept();
    return true;
  }
  async function close() {
    if (!open || (await settle(await confirm.ask(question())))) shown = undefined;
  }
  $effect(() => {
    if ((!shown || phase !== 'opening') && wanted.current?.site_id === site.id) untrack(() => void resume());
  });
  async function resume() {
    const kept = wanted.take(site.id);
    if (!kept || (open && !(await settle(await confirm.ask(question()))))) return;
    shown = { id: kept.id };
  }
  $effect(() => {
    if (shown?.id && phase === 'closed') void refreshKept();
  });
</script>

{#if !shown}
  <div class="card">
    <EmptyState icon="terminal" title={t('title')} text={site.state === 'suspended' ? t('suspended') : t('text')}>
      {#if site.state !== 'suspended'}<button type="button" class="btn btn-primary" onclick={() => (shown = {})}>{t('open')}</button>{/if}
    </EmptyState>
  </div>
{:else}
  {#key shown}
    <TerminalPanel bind:this={panel} bind:phase title={t('title')} label={t('label', { site: site.domain })} {line} kept={shown.id} onopened={() => shown?.id && void refreshKept()} onclose={close} />
  {/key}
{/if}
