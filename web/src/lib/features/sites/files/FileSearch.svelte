<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { siteId } from './folders.ts';
  import { parseMatch, ROOT } from './paths.ts';

  const t = messages('sites.fileSearch', {
    title: 'Find text in files', text: 'Text', help: 'Searches {folder} and the folders below it. Upper and lower case matter. vendor, node_modules and .git are left out.', root: 'all files of the site', noText: 'Enter the text to look for.', go: 'Search', close: 'Close',
    none: 'Nothing found', noneText: 'Check upper and lower case, or search from a higher folder.', count: 'one line found|{count} lines found', truncated: 'There are more. Search for a longer text or in a smaller folder.', line: 'Line {line}',
  });
  let { folder, editUrl, onclose }: { folder: string; editUrl: (path: string) => string; onclose: () => void } = $props();
  const id = siteId();
  let text = $state('');
  let result = $state.raw<Schemas['SearchResult']>();
  const abort = new AbortController();
  const form = new Form(async () => {
    if (!form.check({ text: !text && t('noText') })) return;
    result = undefined;
    result = await ok(api.GET('/sites/{site_id}/files/search', { params: { path: { site_id: id }, query: { path: folder, text } }, signal: abort.signal }));
  }, ['text']);
  function close() {
    abort.abort();
    onclose();
  }
</script>

<Dialog title={t('title')} size="lg" onclose={close} onsubmit={form.submit}>
  {#if form.message && !abort.signal.aborted}<div class="mb-3"><Notice type="error">{form.message}</Notice></div>{/if}
  <TextField label={t('text')} help={t('help', { folder: folder === ROOT ? t('root') : folder })} bind:value={text} mono maxlength={200} autocomplete="off" autocapitalize="off" spellcheck={false} error={form.field('text')} />
  <p class="mt-3 text-xs text-muted" role="status">{result?.matches.length ? t('count', { count: result.matches.length }) : ''}{result?.truncated ? ` ${t('truncated')}` : ''}</p>
  {#if result?.matches.length === 0}<EmptyState icon="search" title={t('none')} text={t('noneText')} />{/if}
  {#if result?.matches.length}
    <ul class="mt-1 divide-y divide-border border-y border-border">
      {#each result.matches as raw, i (i)}
        {const match = $derived(parseMatch(raw))}
        <li><a class="block px-2 py-1.5 hover:bg-surface-3 focus-visible:-outline-offset-2" href={editUrl(match.path)} onclick={close}><span class="block text-[13px] break-all"><span class="font-medium">{match.path}</span>{#if match.line} <span class="text-xs text-subtle">{t('line', { line: match.line })}</span>{/if}</span><span class="block truncate font-mono text-xs text-muted">{match.text}</span></a></li>
      {/each}
    </ul>
  {/if}
  {#snippet footer()}
    <button type="button" class="btn" onclick={close}>{t('close')}</button>
    <SubmitButton label={t('go')} busy={form.busy} />
  {/snippet}
</Dialog>
