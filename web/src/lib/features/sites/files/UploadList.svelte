<script lang="ts">
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import type { Upload, Uploads } from './uploads.svelte.ts';

  const t = messages('sites.uploads', {
    title: 'Uploads', done: 'Uploaded', waiting: 'Waiting', failed: 'Failed', progress: '{name}: {percent} %', percent: '{percent} %', cancel: 'Cancel the upload of {name}', dismiss: 'Remove {name} from this list', retry: 'Try again',
    summary: 'one file uploaded|{count} files uploaded', overall: '{done} of {total} uploaded', overallFailed: '{done} of {total} uploaded, {failed} failed',
  });
  let { uploads }: { uploads: Uploads } = $props();
  const percent = ({ sent, file }: Upload) => (file.size ? Math.floor((sent / file.size) * 100) : 0);
  const done = $derived(uploads.list.filter(({ state }) => state === 'done').length);
  const failed = $derived(uploads.list.filter(({ state }) => state === 'failed').length);
</script>

<p class="sr-only" role="status">{!uploads.active && done ? t('summary', { count: done }) : ''}</p>
{#if uploads.list.length}
  <section class="card" aria-label={t('title')}>
    {#if uploads.list.length > 3}<p class="border-b border-border px-3 py-1.5 text-xs text-muted">{t(failed ? 'overallFailed' : 'overall', { done, total: uploads.list.length, failed })}</p>{/if}
    <ul class="max-h-56 divide-y divide-border overflow-y-auto">
      {#each uploads.list as upload (upload.id)}
        {const over = $derived(upload.state === 'done' || upload.state === 'failed')}
        <li class="flex items-center gap-3 px-3 py-1.5 text-[13px]">
          <Icon name={upload.state === 'done' ? 'check' : upload.state === 'failed' ? 'circle-alert' : 'upload'} class={upload.state === 'done' ? 'text-success' : upload.state === 'failed' ? 'text-danger' : 'text-muted'} />
          <span class="min-w-0 flex-1">
            <span class="block truncate">{upload.name}</span>
            {#if upload.state === 'running'}
              <progress class="meter" max="100" value={percent(upload)} aria-label={t('progress', { name: upload.name, percent: percent(upload) })}></progress>
            {:else if upload.error}<span class="block text-xs text-danger">{upload.error}</span>{/if}
          </span>
          {#if upload.state === 'failed'}<button type="button" class="btn btn-sm" onclick={() => uploads.retry(upload)}>{t('retry')}</button>
          {:else}<span class="text-xs whitespace-nowrap text-muted">{upload.state === 'running' ? t('percent', { percent: percent(upload) }) : upload.state === 'done' ? t('done') : t('waiting')} · {bytes(upload.file.size)}</span>{/if}
          <button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t(over ? 'dismiss' : 'cancel', { name: upload.name })} onclick={() => uploads.remove(upload)}><Icon name="x" /></button>
        </li>
      {/each}
    </ul>
  </section>
{/if}
