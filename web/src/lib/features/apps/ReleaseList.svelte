<script lang="ts">
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Section from '#lib/ui/Section.svelte';
  import State from '#lib/ui/State.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { stateOf, versionOf, type AppDetails, type Release } from './app.ts';
  import { removeRelease } from './actions.ts';
  import GoBack from './GoBack.svelte';

  const t = messages('apps.releases', { title: 'Releases', text: 'The last five stay on the server.', none: 'No releases yet', noneText: 'Each update adds one. You can go back to an earlier one.', number: 'Release {number}', size: 'Image: {size}', dump: 'With a copy of its database', back: 'Go back', backTo: 'Go back to release {number}', remove: 'Delete release {number}' });
  let { details, busy }: { details: AppDetails; busy: boolean } = $props();
  const releases = $derived(details.releases.toSorted((a, b) => b.number - a.number));
  let chosen = $state.raw<Release>();
</script>

<Section title={t('title')} text={t('text')}>
  {#if !releases.length}<EmptyState icon="layers" title={t('none')} text={t('noneText')} />{/if}
  <ul class="divide-y divide-border border-t border-border">
    {#each releases as release (release.number)}
      <li class="flex flex-wrap items-start gap-x-3 gap-y-2 px-4 py-2.5 text-[13px]">
        <div class="min-w-0 flex-1 basis-52">
          <p class="flex flex-wrap items-center gap-x-2 gap-y-1"><span class="font-medium">{t('number', { number: release.number })}</span> <span class="font-mono text-xs break-all">{versionOf(release)}</span> <State {...stateOf(release.state)} /></p>
          <p class="text-xs text-muted"><Time at={release.created_at} />{#if release.actor}{' · '}<span class="break-all">{release.actor}</span>{/if}{#if release.size}{' · '}{t('size', { size: bytes(release.size) })}{/if}</p>
          {#if release.has_dump}<p class="flex items-center gap-1 text-xs text-muted"><Icon name="database" class="size-3" />{t('dump')}</p>{/if}
          {#if release.error}<p class="mt-1 text-xs break-words whitespace-pre-wrap text-danger">{release.error}</p>{/if}
        </div>
        <div class="flex gap-1 empty:hidden">
          {#if release.state === 'ready' && allowed('activateAppRelease')}<button type="button" class="btn btn-sm" aria-label={t('backTo', { number: release.number })} disabled={busy} onclick={() => (chosen = release)}><Icon name="rotate-ccw" />{t('back')}</button>{/if}
          {#if release.number !== details.app.release && release.state !== 'live' && release.state !== 'working' && allowed('deleteAppRelease')}<button type="button" class="btn btn-ghost btn-icon btn-sm" aria-label={t('remove', { number: release.number })} title={t('remove', { number: release.number })} disabled={busy} onclick={() => removeRelease(details.app, release)}><Icon name="trash" /></button>{/if}
        </div>
      </li>
    {/each}
  </ul>
</Section>
{#if chosen}<GoBack {details} release={chosen} onclose={() => (chosen = undefined)} />{/if}
