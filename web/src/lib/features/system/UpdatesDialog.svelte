<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import JobView from '#lib/features/jobs/JobView.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import { updatesAlone } from './components.ts';
  import UpdateList from './UpdateList.svelte';

  const t = messages('system.updateWindow', { title: 'Updates', panel: 'BulwarkCP updates itself on its own page and restarts for a moment.', panelLink: 'Update BulwarkCP', newer: '{name}: {version} is available.', install: 'Install {version}', back: 'Back to the updates', close: 'Close', background: 'You can close this window. The installation goes on.' });
  /** Waiting updates and, once an installation runs, its log. `programs` are those with an update. */
  let { programs, onclose }: { programs: Schemas['Program'][]; onclose: () => void } = $props();
  let job = $state<number>();
  /** Not from the package servers of the system. */
  const separate = $derived(programs.filter(({ id }) => updatesAlone(id) && allowed('installComponent')));

  const install = (component: string) =>
    attempt(async () => (job = await startJob(ok(api.POST('/system/components', { body: { component } })), { log: 'here' })));
</script>

<Dialog title={t('title')} size="lg" {onclose}>
  {#if job !== undefined}
    <div class="flex h-[60dvh] flex-col"><JobView id={job} /></div>
  {:else}
    <div class="grid gap-4">
      {#if programs.some(({ id }) => id === 'panel')}
        <p class="flex flex-wrap items-center gap-2 text-[13px]"><span class="me-auto">{t('panel')}</span><a class="btn btn-sm" href="/system/updates" onclick={onclose}>{t('panelLink')}</a></p>
      {/if}
      {#each separate as { id, name, offered } (id)}
        <p class="flex flex-wrap items-center gap-2 text-[13px]"><span class="me-auto">{t('newer', { name, version: offered })}</span><button type="button" class="btn btn-sm" onclick={() => install(id)}>{t('install', { version: offered })}</button></p>
      {/each}
      <UpdateList onstart={(id) => (job = id)} />
    </div>
  {/if}
  {#snippet footer()}
    {#if job !== undefined}<p class="me-auto self-center text-xs text-muted">{t('background')}</p><button type="button" class="btn" onclick={() => (job = undefined)}><Icon name="arrow-left" />{t('back')}</button>{/if}
    <button type="button" class="btn" onclick={onclose}>{t('close')}</button>
  {/snippet}
</Dialog>
