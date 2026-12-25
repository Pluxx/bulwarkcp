<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { targetsOptions } from '#lib/features/backups/backup.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import CreateSite from '#lib/features/sites/CreateSite.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Section from '#lib/ui/Section.svelte';
  import State from '#lib/ui/State.svelte';

  const t = messages('overview.first', {
    title: 'First steps', site: 'Create your first site', siteText: 'A site is a domain with its own folder, system user and limits.', target: 'Add a place for backups', targetText: 'Sites are backed up there every day once you set a schedule.',
    channel: 'Add a notification channel', channelText: 'Email or a chat app tells you when something needs attention.',
  });
  /** `notifies`: undefined while unknown. */
  let { notifies }: { notifies: boolean | undefined } = $props();
  const targets = createQuery(() => ({ ...targetsOptions(), enabled: allowed('listBackupTargets') }));
  const steps = $derived([
    { title: t('site'), text: t('siteText'), href: '/sites/new', done: false },
    { title: t('target'), text: t('targetText'), href: '/backups/targets', done: Boolean(targets.data?.length) },
    { title: t('channel'), text: t('channelText'), href: '/monitoring/channels', done: Boolean(notifies) },
  ]);
</script>

{#if !allowed('listBackupTargets')}
  <div class="card"><EmptyState icon="globe" title={t('site')} text={t('siteText')}><CreateSite /></EmptyState></div>
{:else}
  <Section title={t('title')}>
    <ol class="divide-y divide-border">
      {#each steps as { title, text, href, done }, i (href)}
        <li class="flex items-center gap-3 px-4 py-2.5">
          <span class="grid size-6 shrink-0 place-content-center rounded-md bg-surface-3 text-xs font-semibold" aria-hidden="true">{i + 1}</span>
          <div class="min-w-0 flex-1"><a class="link text-[13px] font-medium" {href}>{title}</a><p class="text-xs text-muted">{text}</p></div>
          {#if done}<State state="done" />{/if}
        </li>
      {/each}
    </ol>
  </Section>
{/if}
