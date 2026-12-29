<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import NotesSection from '#lib/features/notes/NotesSection.svelte';
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import UsageBar from '#lib/ui/UsageBar.svelte';
  import State from '#lib/ui/State.svelte';
  import RecipeNotes from './RecipeNotes.svelte';
  import StackDisk from './StackDisk.svelte';
  import StackRestarts from './StackRestarts.svelte';
  import StackImages from './StackImages.svelte';
  import StackUpdate from './StackUpdate.svelte';
  import type { Recipe, Stack } from './stack.ts';
  import { coresText, memoryText, portName, reach } from './words.ts';

  const t = messages('docker.overview', {
    containers: 'Containers', noContainers: 'No containers. They appear when the stack is started.', unknown: 'The server could not tell the state of the containers.', ports: 'Ports', noPorts: 'This stack publishes no ports.', limits: 'Limits', memory: 'Memory', used: '{used} of {limit} in use', cpu: 'Processor', tasks: 'Processes',
    firewallOff: 'The firewall is off, so ports marked as closed can be reached too.', firewall: 'Open the firewall page', proxy: 'Give it a domain',
  });
  let { stack, owned, recipe, onpasswords }: { stack: Stack; /** Belongs to an app, which looks after its images and domain. */ owned: boolean; recipe?: Recipe; onpasswords: () => void } = $props();
  const firewall = createQuery(() => ({ queryKey: keys.firewall, queryFn: () => ok(api.GET('/firewall')) }));
  const limit = $derived(stack.limits.memory_mb * 1024 ** 2);
  const icon = (port: Stack['ports'][number]) => (port.http ? 'server' : port.open ? 'globe' : 'lock');
</script>

{#if stack.last_error}<Notice type="error"><span class="break-words">{stack.last_error}</span></Notice>{/if}
{#if recipe}<RecipeNotes {recipe} ports={stack.ports} stackId={stack.id} {onpasswords} />{/if}
<div class="grid items-start gap-4 lg:grid-cols-2">
  <div class="grid gap-4">
    <Section title={t('containers')}>
      {#if stack.containers?.length}
        <ul class="divide-y divide-border">
          {#each stack.containers as container (container.id)}
            <li class="flex items-start gap-3 px-4 py-2.5 text-[13px]">
              <div class="min-w-0 flex-1"><p class="font-medium break-all">{container.name}</p><p class="font-mono text-xs break-all text-muted">{container.image}</p><p class="text-xs text-muted">{container.status}</p></div>
              <State state={container.state} good />
            </li>
          {/each}
        </ul>
      {:else}
        <p class="px-4 py-3 text-[13px] text-muted">{stack.containers || stack.state !== 'active' ? t('noContainers') : t('unknown')}</p>
      {/if}
    </Section>
    {#if recipe && !owned}<StackUpdate {stack} />{/if}
    {#if allowed('getStackImages') && !owned}<StackImages {stack} />{/if}
  </div>
  <div class="grid gap-4">
    <Section title={t('ports')}>
      {#if firewall.data && !firewall.data.active && stack.ports.some((port) => !port.http && !port.open)}
        <div class="p-3 pb-0"><Notice type="warning">{t('firewallOff')} <a class="link" href="/firewall">{t('firewall')}</a></Notice></div>
      {/if}
      {#if stack.ports.length}
        <ul class="divide-y divide-border">
          {#each stack.ports as port, i (i)}
            <li class="flex items-start gap-3 px-4 py-2.5 text-[13px]">
              <Icon name={icon(port)} class="mt-0.5 text-muted" />
              <span class="w-24 shrink-0 font-mono text-xs leading-5">{portName(port)}</span>
              <span class="min-w-0 flex-1 break-words">{reach(port)}{#if port.http}. {#if port.port && !owned && allowed('createSite')}<a class="link" href="/sites/new?kind=proxy&port={port.port}">{t('proxy')}</a>{/if}{/if}</span>
            </li>
          {/each}
        </ul>
      {:else}<p class="px-4 py-3 text-[13px] text-muted">{t('noPorts')}</p>{/if}
    </Section>
    {#if allowed('getStackNotes')}<NotesSection kind="stack" id={stack.id} editable={allowed('setStackNotes')} />{/if}
    <Section title={t('limits')}>
      <dl class="grid grid-cols-[auto_1fr] gap-x-6 gap-y-1.5 px-4 py-3 text-[13px]">
        <dt class="text-muted">{t('memory')}</dt>
        <dd>
          {stack.memory ? t('used', { used: bytes(stack.memory), limit: memoryText(stack.limits.memory_mb) }) : memoryText(stack.limits.memory_mb)}
          {#if stack.memory}<UsageBar label={t('memory')} used={stack.memory} total={limit} class="max-w-60" />{/if}
        </dd>
        <dt class="text-muted">{t('cpu')}</dt><dd>{coresText(stack.limits.cpu_percent)}</dd>
        <dt class="text-muted">{t('tasks')}</dt><dd>{stack.limits.tasks}</dd>
      </dl>
    </Section>
    <StackDisk {stack} {owned} />
    {#if !owned && allowed('setStackRestart')}{#key stack.id}<StackRestarts {stack} />{/key}{/if}
  </div>
</div>
