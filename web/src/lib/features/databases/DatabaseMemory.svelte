<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { onEvent } from '#lib/events/index.svelte.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { isOver, startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import { ENGINES, type Engine } from './queries.ts';

  /** The answer names them as plain text. */
  type Profile = 'small' | 'medium' | 'large';
  const t = messages('databases.memory', {
    title: 'Memory of {engine}', effect: 'Keeps data of all {engine} databases ready in memory. This only helps when the data is larger than the memory it has now.', legend: 'Memory for data',
    small: 'Small (default)', medium: 'Medium', large: 'Large', of: '{size} of the server’s {total}', now: 'in use now', tooSmall: 'This server has too little memory for more.', upgrade: 'After an upgrade to a new version of PostgreSQL, choose the memory again.', missing: '{engine} is not installed on this server.',
    restart: '{engine} restarts for this. For a few seconds, sites and apps cannot reach their databases.', submit: 'Change and restart', cancel: 'Cancel', close: 'Close',
  });
  let { engine, onclose }: { engine: Engine; onclose: () => void } = $props();
  const name = $derived(ENGINES[engine]);
  const query = createQuery(() => ({ queryKey: keys.databases.memory, queryFn: () => ok(api.GET('/database-memory')), staleTime: 0 }));
  const server = $derived(query.data?.servers.find((one) => one.engine === engine));
  // The dialog may be open again while an earlier change still runs.
  $effect(() => onEvent('job', ({ data }) => { if (data.kind === 'database.memory' && isOver(data.state)) void query.refetch(); }));
  let chosen = $state<Profile>();
  const changed = $derived(!!chosen && chosen !== server?.profile);

  const form = new Form(async () => {
    if (!chosen || !changed) return;
    await startJob(ok(api.PUT('/database-memory', { body: { engine, profile: chosen } })));
    onclose();
  });
</script>

<Dialog title={t('title', { engine: name })} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    <p class="text-[13px]">{t('effect', { engine: name })}</p>
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <Load {query} rows={3}>
      {#snippet children({ server_mb })}
        {#if server}
          <fieldset class="grid gap-2">
            <legend class="label">{t('legend')}</legend>
            {#each server.options as { profile, mb } (profile)}
              <label class="choice">
                <input type="radio" class="checkbox mt-0.5" name="profile" value={profile} checked={(chosen ?? server.profile) === profile} onchange={() => (chosen = profile as Profile)} aria-describedby="memory-{profile}" />
                <span class="min-w-0 flex-1"><span class="block text-[13px] font-medium">{t(profile as Profile)}</span><span id="memory-{profile}" class="help mt-0 block">{t('of', { size: bytes(mb * 1024 ** 2), total: bytes(server_mb * 1024 ** 2) })}{#if profile === server.profile}, {t('now')}{/if}</span></span>
              </label>
            {/each}
            {#if engine === 'postgresql' && server.options.length > 1}<p class="text-xs text-muted">{t('upgrade')}</p>{/if}
            {#if server.options.length < 2}<p class="text-xs text-muted">{t('tooSmall')}</p>{/if}
          </fieldset>
          {#if changed}<Notice type="warning">{t('restart', { engine: name })}</Notice>{/if}
        {:else}<p class="text-[13px]">{t('missing', { engine: name })}</p>{/if}
      {/snippet}
    </Load>
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t(server && server.options.length < 2 ? 'close' : 'cancel')}</button>
    {#if server && server.options.length > 1}<SubmitButton label={t('submit')} busy={form.busy} disabled={!changed} />{/if}
  {/snippet}
</Dialog>
