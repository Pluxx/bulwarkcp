<script lang="ts">
  import { attempt } from '#lib/attempt.ts';
  import { onEvent } from '#lib/events/index.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { isOver } from '#lib/jobs.svelte.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import { installComponent } from './queries.ts';

  const t = messages('databases.install', { install: 'Install {name}', installing: 'Installing {name}…', missing: '{name} is not installed on this server.', ask: 'Ask an admin to install it.' });
  /** Says that a component is missing and installs it. */
  let { component, name, text, oninstalled }: { component: string; name: string; text?: string; oninstalled?: () => void } = $props();
  let job = $state<number>();
  let busy = $state(false);

  $effect(() =>
    onEvent('job', ({ data }) => {
      if (data.id !== job || !isOver(data.state)) return;
      busy = false;
      if (data.state === 'done') oninstalled?.();
    }),
  );
  async function install() {
    busy = true;
    if (!(await attempt(async () => (job = await installComponent(component))))) busy = false;
  }
</script>

<div class="flex flex-wrap items-center gap-x-4 gap-y-2 rounded-lg border border-border bg-surface px-4 py-3">
  <p class="min-w-0 flex-1 basis-60 text-[13px]"><span class="font-medium">{t('missing', { name })}</span> <span class="text-muted">{text}{#if !allowed('installComponent')}{' '}{t('ask')}{/if}</span></p>
  {#if allowed('installComponent')}
    <button type="button" class="btn btn-sm" disabled={busy} onclick={install}><Icon name={busy ? 'loader' : 'download'} class={busy ? 'spin' : ''} />{busy ? t('installing', { name }) : t('install', { name })}</button>
  {/if}
</div>
