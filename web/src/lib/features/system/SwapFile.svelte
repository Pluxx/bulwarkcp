<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { jobOver, startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';

  const t = messages('system.swap', {
    title: 'Swap', text: 'When memory runs short, the server moves rarely used parts of it to the disk instead of ending programs.', file: 'Swap file of the panel', other: 'Other swap', used: 'In use', most: 'Largest possible size', none: 'None',
    inactive: 'The swap file is set up but not in use. Save its size again to repair it.',
    size: 'Size in MB', suggested: 'Suggested for this server: {size} MB.', enough: 'This server has enough swap.', range: 'Enter 128 to 65536.', noRoom: 'There is not enough room on the disk.', create: 'Create swap file', resize: 'Change size', remove: 'Remove swap file',
    removeTitle: 'Remove the swap file?', removeBody: 'What is in it moves back into memory. If there is not enough memory, programs can be ended.',
    problem_filesystem: 'The file system of this server can’t hold a swap file.', problem_container: 'This server is a container. Its swap is set on the host.',
  });
  const MIB = 1024 ** 2;
  const query = createQuery(() => ({ queryKey: keys.system.swap, queryFn: () => ok(api.GET('/system/swap')) }));
  let typed = $state<number | null>();
  let changing = $state(false);
  const size = $derived(typed === undefined ? Math.round((query.data?.file_bytes ?? 0) / MIB) || query.data?.suggested_mb || 1024 : typed);

  async function set(size_mb: number) {
    changing = true;
    try {
      await jobOver(await startJob(ok(api.PUT('/system/swap', { body: { size_mb } }))));
      typed = undefined;
      await Promise.all([keys.system.swap, keys.system.hardware].map((queryKey) => queryClient.invalidateQueries({ queryKey })));
    } finally {
      changing = false;
    }
  }
  const form = new Form(async () => {
    const most = query.data?.free_bytes ?? 0;
    const fits = size !== null && Number.isInteger(size) && size >= 128 && size <= 65_536;
    if (!form.check({ size_mb: !fits ? t('range') : size * MIB > most && t('noRoom') })) return;
    // Changing the file empties it first, just as removing it does.
    if (query.data?.file_bytes && query.data.used_bytes && !(await confirmAction({ title: t('resize'), body: t('removeBody'), action: t('resize'), danger: true }))) return;
    await set(size!);
  }, ['size_mb']);
  async function remove() {
    if (await confirmAction({ title: t('removeTitle'), body: t('removeBody'), action: t('remove'), danger: true })) await attempt(() => set(0));
  }
</script>

{#snippet fact(label: string, value: number)}<div><dt class="text-xs text-muted">{label}</dt><dd class="text-[13px] font-medium tabular-nums">{value ? bytes(value) : t('none')}</dd></div>{/snippet}

<Section title={t('title')} text={t('text')}>
  <Load {query} rows={4}>
    {#snippet children(swap)}
      <dl class="grid grid-cols-2 gap-x-4 gap-y-3 px-4 pb-4 sm:grid-cols-4">
        {@render fact(t('file'), swap.file_bytes)}{@render fact(t('other'), swap.other_bytes)}{@render fact(t('used'), swap.used_bytes)}{@render fact(t('most'), swap.free_bytes)}
      </dl>
      {#if swap.file_bytes && !swap.active}<div class="px-4 pb-4"><Notice type="warning">{t('inactive')}</Notice></div>{/if}
      {#if swap.problem}<div class="px-4 pb-4"><Notice>{t(`problem_${swap.problem}`)}</Notice></div>
      {:else if allowed('setSwap')}
        <form class="grid gap-3 border-t border-border p-4" novalidate onsubmit={form.submit}>
          {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
          <TextField label={t('size')} type="number" min={128} max={65536} step={1} bind:value={() => size, (value) => (typed = value)} help={swap.suggested_mb ? t('suggested', { size: swap.suggested_mb }) : t('enough')} class="max-w-xs" required disabled={changing} error={form.field('size_mb')} />
          <div class="flex flex-wrap gap-2">
            <SubmitButton label={swap.file_bytes ? t('resize') : t('create')} busy={changing} />
            {#if swap.file_bytes}<button type="button" class="btn btn-danger" disabled={changing} onclick={remove}>{t('remove')}</button>{/if}
          </div>
        </form>
      {/if}
    {/snippet}
  </Load>
</Section>
