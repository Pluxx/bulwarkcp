<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Load from '#lib/ui/Load.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import PushSwitch from './PushSwitch.svelte';
  import { awake, codingOptions } from './queries.ts';
  import ToolList from './ToolList.svelte';

  const t = messages('coding.setup', { coding: 'Agents', title: 'Programs and settings', room: '{awake} of at most {most} consoles are awake. Each may use up to {each} of memory, and {free} are available.' });
  const query = createQuery(() => codingOptions());
</script>

<PageHeader title={t('title')} parents={[{ label: t('coding'), href: '/coding' }]} />
<Page>
  <Load {query}>
    {#snippet children({ tools, workspaces, enough_memory, available_mb, console_mb, max_awake })}
      <div class="grid gap-8">
        <ToolList {tools} />
        <PushSwitch />
        {#if enough_memory}<p class="text-[13px] text-muted">{t('room', { awake: awake(workspaces).length, most: max_awake, each: bytes(console_mb * 1024 ** 2), free: bytes(available_mb * 1024 ** 2) })}</p>{/if}
      </div>
    {/snippet}
  </Load>
</Page>
