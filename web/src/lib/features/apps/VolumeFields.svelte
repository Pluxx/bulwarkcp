<script lang="ts">
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';

  const t = messages('apps.volumes', { title: 'Volumes', help: 'Folders whose files stay when a new version starts, for example for uploads.', name: 'Name of volume {n}', path: 'Path of volume {n} in the container', add: 'Add volume', remove: 'Remove volume {n}', removed: 'Its data stays on the server until the app is deleted. Add it again under the same name to use it.' });
  let { volumes = $bindable(), stored, error }: { /** What the running app has. */ stored: Schemas['AppVolume'][]; volumes: Schemas['AppVolume'][]; error?: string } = $props();
  const uid = $props.id();
  const removed = $derived(stored.filter(({ name }) => !volumes.some((volume) => volume.name.trim() === name)));
  const described = $derived(error ? `${uid}-error` : undefined);
</script>

<fieldset>
  <legend class="label">{t('title')}</legend>
  <p class="help mt-0 mb-2">{t('help')}</p>
  {#if error}<p id="{uid}-error" class="mb-2 flex items-start gap-1 text-xs text-danger"><Icon name="circle-alert" class="mt-px size-3.5" />{error}</p>{/if}
  <ul class="grid gap-2">
    {#each volumes as volume, i (volume)}
      <li class="flex gap-2">
        <input class="input min-w-0 flex-1 font-mono" aria-label={t('name', { n: i + 1 })} placeholder="data" maxlength="24" autocomplete="off" autocapitalize="off" spellcheck="false" aria-invalid={error ? 'true' : undefined} aria-describedby={described} bind:value={volume.name} />
        <input class="input min-w-0 flex-2 font-mono" aria-label={t('path', { n: i + 1 })} placeholder="/data" maxlength="200" autocomplete="off" autocapitalize="off" spellcheck="false" aria-invalid={error ? 'true' : undefined} aria-describedby={described} bind:value={volume.path} />
        <button type="button" class="btn btn-ghost btn-icon shrink-0" aria-label={t('remove', { n: i + 1 })} title={t('remove', { n: i + 1 })} onclick={() => (volumes = volumes.filter((one) => one !== volume))}><Icon name="trash" /></button>
      </li>
    {/each}
  </ul>
  <div role="status" class="grid gap-1 text-[13px] text-muted not-empty:my-2">
    {#each removed as { name } (name)}<p class="flex items-start gap-2"><Icon name="info" class="mt-0.5" /><span class="min-w-0"><span class="font-mono break-all">{name}</span>: {t('removed')}</span></p>{/each}
  </div>
  {#if volumes.length < 10}<button type="button" class="btn btn-sm {volumes.length ? 'mt-2' : ''}" onclick={() => (volumes = [...volumes, { name: '', path: '' }])}><Icon name="plus" />{t('add')}</button>{/if}
</fieldset>
