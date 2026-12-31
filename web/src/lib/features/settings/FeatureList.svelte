<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { SvelteSet } from 'svelte/reactivity';
  import { api, ok } from '#lib/api/client.ts';
  import type { FeatureName, Schemas } from '#lib/api/types.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { jobOver, startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed, refreshSession } from '#lib/session.svelte.ts';
  import { toastError } from '#lib/toast.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import type { IconName } from '#lib/ui/icons.ts';
  import Load from '#lib/ui/Load.svelte';
  import SearchField from '#lib/ui/SearchField.svelte';
  import Switch from '#lib/ui/Switch.svelte';

  type Feature = Schemas['Feature'];
  const t = messages('settings.features', {
    intro: 'Everything here is optional. A feature that is off runs nothing and uses no memory.', uses: 'Needs: {cost}', adds: 'Installs: {packages}', find: 'Find a feature', none: 'No feature matches.',
    toggle: 'Feature {title}', busy: 'Changing…', offTitle: 'Switch off “{title}”?', offBody: 'Its pages disappear and its services stop. Data and installed packages stay, so you can switch it on again.',
    offStacks: '{count} running stack stops now, with all its containers. Nobody can reach it until you switch Docker on again; then it starts by itself. Data stays.|{count} running stacks stop now, with all their containers. Nobody can reach them until you switch Docker on again; then they start by themselves. Data stays.',
    offNoStacks: 'No stack is running. Docker’s background processes end. Your stacks and their data stay.',
    offDatabases: 'The database servers and LDB stop, and stay off after a restart of the server. This works only when no database is left.',
    offMail: 'Sites can no longer send through your mail provider.', offCoding: 'All consoles end now. The workspaces with their files and the installed agents stay.', offMap: 'The map and the flags in the audit log disappear, and the list of countries is deleted from this server.', offQuota: 'The file system no longer stops a site at its limit. The count every hour goes on, and all files stay.',
    offVpn: 'All devices lose their connection now, also yours if you are here through the VPN. They stay in the list and work again once you switch the VPN on.',
    off: 'Switch off', onlyOwner: 'Only an owner can switch features on or off.',
  });
  const ICONS: Record<FeatureName, IconName> = { docker: 'docker', databases: 'database', traffic: 'chart', uptime: 'heartbeat', terminal: 'terminal', coding: 'terminal-ai', ssh: 'key', assistant: 'sparkles', agents: 'bot', cloud: 'cloud', logcheck: 'report-search', diskhealth: 'hard-drive', mail: 'mail', quota: 'gauge', errors: 'circle-alert', drives: 'folder', attackmap: 'map', vpn: 'vpn' };
  const query = createQuery(() => ({ queryKey: keys.features, queryFn: () => ok(api.GET('/features')) }));
  let wanted = $state('');
  const fits = ({ title, summary }: Feature) => `${title} ${summary}`.toLowerCase().includes(wanted.trim().toLowerCase());
  /** Features with a running job. */
  const changing = new SvelteSet<FeatureName>();

  /** Says what will stop. */
  async function consequences(name: FeatureName): Promise<string> {
    if (name === 'databases') return t('offDatabases');
    if (name === 'mail') return t('offMail');
    if (name === 'quota') return t('offQuota');
    if (name === 'coding') return t('offCoding');
    if (name === 'attackmap') return t('offMap');
    if (name === 'vpn') return t('offVpn');
    if (name !== 'docker') return t('offBody');
    const count = (await ok(api.GET('/stacks'))).filter((stack) => stack.state === 'active').length;
    return count ? t('offStacks', { count }) : t('offNoStacks');
  }

  async function change({ name, title, needs }: Feature, enabled: boolean) {
    try {
      if (!enabled && !(await confirmAction({ title: t('offTitle', { title }), body: await consequences(name), action: t('off'), danger: true }))) return;
      changing.add(name);
      await jobOver(await startJob(ok(api.PUT('/features/{name}', { params: { path: { name } }, body: { enabled } })), { log: enabled && needs.length ? 'window' : false }));
      await Promise.all([refreshSession(), queryClient.invalidateQueries({ queryKey: keys.features })]);
    } catch (error) {
      toastError(error);
    }
    changing.delete(name);
  }
</script>

<div class="max-w-4xl">
  <div class="mb-3 flex flex-wrap items-center gap-x-4 gap-y-2">
    <p class="min-w-0 flex-1 basis-72 text-[13px] text-muted">{t('intro')} {#if !allowed('setFeature')}{t('onlyOwner')}{/if}</p>
    <SearchField label={t('find')} bind:value={wanted} class="w-56 max-sm:w-full" />
  </div>
  <div class="card">
    <Load {query} rows={6}>
      {#snippet children(features)}
        <ul class="divide-y divide-border">
          {#each features.filter(fits) as item (item.name)}
            <li class="flex items-start gap-3 px-4 py-2.5">
              <Icon name={ICONS[item.name]} class="mt-0.5 {item.enabled ? 'text-accent' : 'text-muted'}" />
              <div class="min-w-0 flex-1">
                <h2 class="text-[15px] font-semibold">{item.title}</h2>
                <p class="text-[13px] text-muted">{item.summary}</p>
                <p class="mt-0.5 text-xs text-subtle">{t('uses', { cost: item.cost })} {#if item.needs.length}{t('adds', { packages: item.needs.join(', ') })}{/if}</p>
              </div>
              {#if changing.has(item.name)}
                <span class="flex min-h-6 items-center gap-1.5 text-[13px] text-muted" role="status"><Icon name="loader" class="spin" />{t('busy')}</span>
              {:else}
                <Switch label={t('toggle', { title: item.title })} checked={item.enabled} disabled={!allowed('setFeature')} onchange={(enabled) => change(item, enabled)} />
              {/if}
            </li>
          {:else}
            <li class="px-4 py-3 text-[13px] text-muted">{t('none')}</li>
          {/each}
        </ul>
      {/snippet}
    </Load>
  </div>
</div>
