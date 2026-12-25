<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { SvelteSet } from 'svelte/reactivity';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Menu from '#lib/ui/Menu.svelte';
  import Section from '#lib/ui/Section.svelte';
  import State from '#lib/ui/State.svelte';
  import ChannelForm from './ChannelForm.svelte';
  import { channelsOptions, type Channel } from './channels.ts';
  import { kindName, severityName } from './texts.ts';

  const t = messages('channels', {
    title: 'Notification channels', text: 'Alerts are sent to every channel that is on.', add: 'Add channel', none: 'No channels yet', noneText: 'Without one you only see alerts when you open the panel.',
    test: 'Send test', testLabel: 'Send test to {name}', testing: 'Sending…', sent: 'Test sent to {name}. Check that it arrived.', failed: 'Last message failed', on: 'On', off: 'Off',
    more: 'Actions for {name}', edit: 'Change', remove: 'Delete', removeTitle: 'Delete the channel “{name}”?', removeBody: 'Alerts are no longer sent there. Its connection details are deleted.', removeAction: 'Delete channel', removed: 'Channel deleted',
  });
  const query = createQuery(channelsOptions);
  const testing = new SvelteSet<number>();
  let editing = $state.raw<{ channel?: Channel }>();
  const refresh = () => queryClient.invalidateQueries({ queryKey: keys.channels });

  async function test({ id, name }: Channel) {
    if (testing.has(id)) return;
    testing.add(id);
    if (await attempt(() => ok(api.POST('/channels/{id}/test', { params: { path: { id } } })))) toast(t('sent', { name }), { type: 'success' });
    testing.delete(id);
    await refresh(); // the result is stored with the channel
  }
  async function remove({ id, name }: Channel) {
    if (!(await confirmAction({ title: t('removeTitle', { name }), body: t('removeBody'), action: t('removeAction'), danger: true }))) return;
    await attempt(async () => {
      await ok(api.DELETE('/channels/{id}', { params: { path: { id } } }));
      await refresh();
      toast(t('removed'), { type: 'success' });
    });
  }
</script>

{#snippet add()}<button type="button" class="btn btn-sm btn-primary" onclick={() => (editing = {})}><Icon name="plus" />{t('add')}</button>{/snippet}

<Section title={t('title')} text={t('text')}>
  {#snippet actions()}{#if query.data?.length}{@render add()}{/if}{/snippet}
  <Load {query} rows={3}>
    {#snippet children(channels)}
      {#if channels.length === 0}<EmptyState icon="message" heading="h3" title={t('none')} text={t('noneText')}>{@render add()}</EmptyState>{/if}
      <ul class="divide-y divide-border">
        {#each channels as channel (channel.id)}
          <li class="flex flex-wrap items-center gap-x-3 gap-y-2 px-4 py-2.5">
            <div class="min-w-0 flex-1 basis-52">
              <h3 class="text-[13px] font-medium break-words">{channel.name}</h3>
              <p class="text-xs text-muted">{kindName(channel.kind)} · {severityName(channel.min_severity)}</p>
              {#if channel.last_error}<p class="mt-0.5 flex items-start gap-1 text-xs text-danger"><Icon name="circle-alert" class="mt-px size-3.5" /><span>{t('failed')}: {channel.last_error}</span></p>{/if}
            </div>
            <State state={channel.enabled ? 'enabled' : 'disabled'} label={channel.enabled ? t('on') : t('off')} />
            <button type="button" class="btn btn-sm" aria-label={t('testLabel', { name: channel.name })} aria-busy={testing.has(channel.id)} onclick={() => test(channel)}>{testing.has(channel.id) ? t('testing') : t('test')}</button>
            <Menu
              label={t('more', { name: channel.name })}
              items={[{ label: t('edit'), icon: 'pencil', run: () => (editing = { channel }) }, { label: t('remove'), icon: 'trash', danger: true, separated: true, run: () => void remove(channel) }]}
            />
          </li>
        {/each}
      </ul>
    {/snippet}
  </Load>
</Section>
{#if editing}<ChannelForm channel={editing.channel} onclose={() => (editing = undefined)} />{/if}
