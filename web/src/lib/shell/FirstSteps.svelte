<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { targetsOptions } from '#lib/features/backups/backup.ts';
  import { channelsOptions } from '#lib/features/monitoring/channels.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Popover from '#lib/ui/Popover.svelte';
  import State from '#lib/ui/State.svelte';

  const t = messages('overview.first', {
    title: 'First steps', site: 'Create your first site', siteText: 'A site is a domain with its own folder, system user and limits.', target: 'Add a place for backups', targetText: 'Sites are backed up there every day once you set a schedule.',
    channel: 'Add a notification channel', channelText: 'Email or a chat app tells you when something needs attention.',
  });
  const KEY = 'bcp.first-steps';
  const read = () => {
    try {
      return localStorage.getItem(KEY) === 'seen';
    } catch {
      return false;
    }
  };
  /** Opened once in this browser: then the button goes, as soon as its panel closes. */
  let seen = $state(read());
  function remember() {
    try {
      localStorage.setItem(KEY, 'seen');
    } catch {
      // storage blocked: lasts until the page is closed
    }
  }
  function closed() {
    if (document.activeElement?.closest('[data-first-steps]')) document.getElementById('main')?.focus(); // its button is about to go
    seen = true;
  }
  const wanted = $derived(!seen && allowed('createSite') && allowed('listBackupTargets'));
  const dashboard = createQuery(() => ({ queryKey: keys.dashboard, queryFn: () => ok(api.GET('/dashboard')), enabled: wanted }));
  const fresh = $derived(dashboard.data && dashboard.data.sites + dashboard.data.stacks === 0);
  let opened = $state(false);
  const targets = createQuery(() => ({ ...targetsOptions(), enabled: opened }));
  const channels = createQuery(() => ({ ...channelsOptions(), enabled: opened && allowed('listChannels') }));
  const steps = $derived([
    { title: t('site'), text: t('siteText'), href: '/sites/new', done: false },
    { title: t('target'), text: t('targetText'), href: '/backups/targets', done: Boolean(targets.data?.length) },
    { title: t('channel'), text: t('channelText'), href: '/monitoring/channels', done: Boolean(channels.data?.some(({ enabled }) => enabled)) },
  ]);
  $effect(() => {
    if (fresh === false) remember(); // no need to ask again at the next visit
  });
</script>

{#if wanted && fresh}
  <span class="contents" data-first-steps>
    <Popover label={t('title')} class="btn btn-ghost btn-icon" onopen={() => { opened = true; remember(); }} onclose={closed}>
      {#snippet trigger()}<Icon name="list-checks" />{/snippet}
      {#snippet children(close)}{@render list(close)}{/snippet}
    </Popover>
  </span>
{/if}

{#snippet list(close: () => void)}
  <ol class="w-88 max-w-[calc(100vw-1rem)] divide-y divide-border">
    {#each steps as { title, text, href, done }, i (href)}
      <li class="flex items-center gap-3 px-3 py-2.5">
        <span class="grid size-6 shrink-0 place-content-center rounded-md bg-surface-3 text-xs font-semibold" aria-hidden="true">{i + 1}</span>
        <div class="min-w-0 flex-1"><a class="link text-[13px] font-medium" {href} onclick={close}>{title}</a><p class="text-xs text-muted">{text}</p></div>
        {#if done}<State state="done" />{/if}
      </li>
    {/each}
  </ol>
{/snippet}
