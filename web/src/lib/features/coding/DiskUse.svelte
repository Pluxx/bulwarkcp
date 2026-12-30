<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';

  const t = messages('coding.disk', {
    use: '{size} on the disk', caches: '{size} of it caches', large: 'That is a lot. Large folders such as node_modules of old projects can go in the file manager.', clean: 'Delete caches', title: 'Delete {size} of caches?',
    text: 'Programs download again what they need, such as packages and test browsers. Projects, sign-ins and settings stay.',
  });
  const LARGE = 20 * 1024 ** 3;
  const WORTH = 100 * 1024 ** 2;
  let { workspace }: { workspace: number } = $props();
  const params = $derived({ path: { id: workspace } });
  // Counting the files is work for the disk, so not at every look.
  const query = createQuery(() => ({ queryKey: ['workspace-disk', workspace], queryFn: () => ok(api.GET('/coding/workspaces/{id}/disk', { params })), staleTime: 600_000 }));
  let busy = $state(false);

  async function clean(size: string) {
    if (!(await confirmAction({ title: t('title', { size }), body: t('text'), action: t('clean') }))) return;
    busy = true;
    await attempt(() => ok(api.POST('/coding/workspaces/{id}/disk/clean', { params })));
    await query.refetch();
    busy = false;
  }
</script>

{#if query.data}
  {const disk = $derived(query.data)}
  <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted">
    <p>{t('use', { size: bytes(disk.bytes) })}{#if disk.cache_bytes >= WORTH}, {t('caches', { size: bytes(disk.cache_bytes) })}{/if}{#if disk.bytes >= LARGE}. {t('large')}{/if}</p>
    {#if disk.cache_bytes >= WORTH}<button type="button" class="btn btn-sm" disabled={busy} onclick={() => clean(bytes(disk.cache_bytes))}>{t('clean')}</button>{/if}
  </div>
{/if}
