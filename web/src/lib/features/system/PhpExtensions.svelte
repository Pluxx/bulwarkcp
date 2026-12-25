<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import JobView from '#lib/features/jobs/JobView.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import TextField from '#lib/ui/TextField.svelte';

  const t = messages('system.extensions', {
    title: 'Extensions of PHP {version}', intro: 'They apply to all sites with PHP {version}, which restart for a moment after a change. If a site doesn’t start with a new extension, it is removed again.', find: 'Find an extension', findHelp: 'For example solr, ldap or imap', installed: 'Installed', available: 'Available', needed: 'Always there', install: 'Install', installLabel: 'Install {name}', remove: 'Remove', removeLabel: 'Remove {name}',
    removeTitle: 'Remove {name} from PHP {version}?', removeBody: 'Sites with PHP {version} that use this extension stop working. You can install it again at any time.', none: 'No extension matches', noneText: 'Check the spelling, or look under another PHP version.', back: 'Back to the list', close: 'Close', background: 'You can close this window. The job goes on.',
  });
  let { version, onclose }: { version: string; onclose: () => void } = $props();
  let search = $state('');
  let job = $state<number>();
  const query = createQuery(() => ({ queryKey: [...keys.system.info, 'extensions', version], queryFn: () => ok(api.GET('/system/php/{version}/extensions', { params: { path: { version } } })) }));
  const matching = (list: Schemas['PhpExtension'][]) => {
    const words = search.trim().toLowerCase().replace(/^php[\d.]*-?/, '');
    return list.filter(({ name, description }) => name.includes(words) || description.toLowerCase().includes(words));
  };
  async function change({ name }: Schemas['PhpExtension'], installed: boolean) {
    if (!installed && !(await confirmAction({ title: t('removeTitle', { name, version }), body: t('removeBody', { version }), action: t('remove'), danger: true }))) return;
    await attempt(async () => (job = await startJob(ok(api.POST('/system/php/{version}/extensions', { params: { path: { version } }, body: { name, installed } })), { log: 'here' })));
  }
</script>

<Dialog title={t('title', { version })} size="lg" {onclose}>
  {#if job !== undefined}
    <div class="flex h-[60dvh] flex-col"><JobView id={job} /></div>
  {:else}
    <div class="grid gap-4">
      <p class="text-[13px] text-muted">{t('intro', { version })}</p>
      <TextField label={t('find')} type="search" bind:value={search} help={t('findHelp')} class="max-w-sm" autocomplete="off" spellcheck={false} />
      <Load {query} rows={8}>
        {#snippet children(list)}
          {const found = $derived(matching(list))}
          {#if !found.length}<EmptyState icon="search" title={t('none')} text={t('noneText')} />{/if}
          {#each [true, false] as installed (installed)}
            {const part = $derived(found.filter((one) => one.installed === installed))}
            {#if part.length}
              <section>
                <h3 class="mb-1 text-[13px] font-semibold">{t(installed ? 'installed' : 'available')} <span class="font-normal text-muted">({part.length})</span></h3>
                <ul class="divide-y divide-border border-y border-border">
                  {#each part as item (item.name)}
                    <li class="flex items-center gap-3 py-1.5">
                      <div class="min-w-0 flex-1"><p class="text-[13px] font-medium">{item.name}</p><p class="text-xs text-muted" lang="en">{item.description}</p></div>
                      {#if item.needed && installed}<span class="flex items-center gap-1 text-xs text-muted"><Icon name="check" class="size-3.5" />{t('needed')}</span>
                      {:else if allowed('changePhpExtension')}<button type="button" class="btn btn-sm {installed ? 'btn-ghost' : ''}" aria-label={t(installed ? 'removeLabel' : 'installLabel', { name: item.name })} onclick={() => change(item, !installed)}>{t(installed ? 'remove' : 'install')}</button>{/if}
                    </li>
                  {/each}
                </ul>
              </section>
            {/if}
          {/each}
        {/snippet}
      </Load>
    </div>
  {/if}
  {#snippet footer()}
    {#if job !== undefined}<p class="me-auto self-center text-xs text-muted">{t('background')}</p><button type="button" class="btn" onclick={() => { job = undefined; void query.refetch(); }}><Icon name="arrow-left" />{t('back')}</button>{/if}
    <button type="button" class="btn" onclick={onclose}>{t('close')}</button>
  {/snippet}
</Dialog>
