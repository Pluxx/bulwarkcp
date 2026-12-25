<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import { ROOT } from './files/paths.ts';
  import type { Site } from './site.ts';

  const t = messages('sites.putCode', { title: 'Put your code here', text: 'This site has no files yet.', upload: 'Upload files', git: 'Set up Git deploy', sftp: 'Add an SFTP key' });
  /** Shown while a site has nothing but its empty public folder. */
  let { site }: { site: Site } = $props();
  const docroot = $derived(site.config.docroot || ROOT);
  const list = async (path: string) => (await ok(api.GET('/sites/{site_id}/files', { params: { path: { site_id: site.id }, query: { path } } }))).entries;
  async function isEmpty(): Promise<boolean> {
    const root = await list(ROOT);
    return root.every(({ name }) => name === docroot.split('/')[0]) && (!root.length || !(await list(docroot)).length);
  }
  const empty = createQuery(() => ({ queryKey: keys.sites.sub(site.id, 'empty'), queryFn: isEmpty, staleTime: 0 }));
</script>

{#if empty.data}
  <section class="card flex flex-wrap items-center gap-x-4 gap-y-3 p-4" aria-labelledby="put-code">
    <div class="min-w-0 flex-1 basis-48"><h2 id="put-code" class="text-[15px] font-semibold">{t('title')}</h2><p class="text-[13px] text-muted">{t('text')}</p></div>
    <div class="flex flex-wrap gap-2">
      <a class="btn btn-primary" href="/sites/{site.id}/files?path={encodeURIComponent(docroot)}"><Icon name="upload" />{t('upload')}</a>
      <a class="btn" href="/sites/{site.id}/deploy"><Icon name="git-branch" />{t('git')}</a>
      {#if allowed('listSshKeys')}<a class="btn" href="/sites/{site.id}/sftp"><Icon name="key" />{t('sftp')}</a>{/if}
    </div>
  </section>
{/if}
