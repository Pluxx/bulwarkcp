<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import { moveToTrash, resume, suspend } from '../actions.ts';
  import { mainDomain, type Site } from '../site.ts';

  const t = messages('sites.danger', {
    title: 'Danger zone', suspend: 'Suspend site', suspendText: 'Takes the site offline, stops its processes and scheduled commands and closes SFTP. Nothing is deleted.', resume: 'Bring online', resumeText: 'The site is suspended. Bring it back for visitors.',
    trash: 'Move to trash', trashText: 'Takes the site offline. After 7 days its files and databases are deleted for good; until then you can restore it.',
  });
  let { site }: { site: Site } = $props();
  const target = $derived({ id: site.id, name: site.name, domain: mainDomain(site) });
  const suspended = $derived(site.state === 'suspended');
</script>

{#if allowed('trashSite') || allowed('suspendSite')}
  <section class="card border-danger" aria-labelledby="danger">
    <h2 id="danger" class="border-b border-border px-4 py-2.5 text-[15px] font-semibold">{t('title')}</h2>
    <div class="divide-y divide-border">
      {#if allowed('suspendSite')}
        <div class="flex flex-wrap items-center gap-3 px-4 py-3">
          <p class="min-w-0 flex-1 basis-60 text-[13px] text-muted">{suspended ? t('resumeText') : t('suspendText')}</p>
          {#if suspended}<button type="button" class="btn" onclick={() => resume(site.id)}><Icon name="play" />{t('resume')}</button>{:else}<button type="button" class="btn" onclick={() => suspend(target)}><Icon name="pause" />{t('suspend')}</button>{/if}
        </div>
      {/if}
      {#if allowed('trashSite')}
        <div class="flex flex-wrap items-center gap-3 px-4 py-3">
          <p class="min-w-0 flex-1 basis-60 text-[13px] text-muted">{t('trashText')}</p>
          <button type="button" class="btn btn-danger" onclick={() => moveToTrash(target)}><Icon name="trash" />{t('trash')}</button>
        </div>
      {/if}
    </div>
  </section>
{/if}
