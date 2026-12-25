<script lang="ts">
  import { onMount } from 'svelte';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import DiffView from '../DiffView.svelte';
  import type { SiteConfig } from '../site.ts';
  import { changedFiles } from './form.ts';

  const t = messages('sites.preview', {
    title: 'Preview changes', text: 'These configuration files on the server will change. Nothing is saved yet.', none: 'No configuration file changes', noneText: 'You can save anyway.',
    created: 'new file', deleted: 'will be removed', diff: 'Changes in {path}', back: 'Back to the settings', save: 'Save changes',
  });
  type Props = { id: number; config: SiteConfig; onclose: () => void; onsave: () => void; onfail: (error: unknown) => void };
  let { id, config, onclose, onsave, onfail }: Props = $props();
  let files = $state.raw<Schemas['ConfigDiff'][]>();
  onMount(() => {
    const abort = new AbortController();
    ok(api.POST('/sites/{site_id}/preview', { params: { path: { site_id: id } }, body: { config }, signal: abort.signal }))
      .then((preview) => (files = changedFiles(preview)))
      .catch((error) => !abort.signal.aborted && onfail(error));
    return () => abort.abort();
  });
</script>

<Dialog title={t('title')} size="xl" {onclose}>
  {#if !files}<Skeleton class="h-40" />
  {:else if files.length === 0}<EmptyState icon="check" title={t('none')} text={t('noneText')} />
  {:else}
    <p class="mb-3 text-[13px] text-muted">{t('text')}</p>
    <div class="grid gap-4">
      {#each files as { path, current, next } (path)}
        <section class="min-w-0">
          <h3 class="mb-1 font-mono text-xs font-semibold break-all">{path}{#if !current} <span class="font-sans font-normal text-muted">({t('created')})</span>{:else if !next} <span class="font-sans font-normal text-muted">({t('deleted')})</span>{/if}</h3>
          <DiffView label={t('diff', { path })} before={current} after={next} class="max-h-80" />
        </section>
      {/each}
    </div>
  {/if}
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('back')}</button>
    <button type="button" class="btn btn-primary" disabled={!files} onclick={onsave}>{t('save')}</button>
  {/snippet}
</Dialog>
