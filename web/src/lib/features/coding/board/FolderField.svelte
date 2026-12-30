<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import Select from '#lib/ui/Select.svelte';
  import TextField from '#lib/ui/TextField.svelte';

  const t = messages('coding.board.folder', { label: 'Project folder', all: 'The whole workspace', other: 'Another folder…', name: 'Name of the folder', help: 'Such as shop or clients/shop.' });
  let { value = $bindable(), folders, error }: { value: string; folders: string[]; error: string | undefined } = $props();
  /** No folder can have this name. */
  const OTHER = '/';
  let typing = $state(false);
  const options = $derived([...(folders.includes(value) || typing ? folders : [value, ...folders]).map((folder) => ({ value: folder, label: folder === '.' ? t('all') : folder })), { value: OTHER, label: t('other') }]);
  function choose(folder: string) {
    typing = folder === OTHER;
    value = typing ? '' : folder;
  }
</script>

<div class="grid gap-4">
  <Select label={t('label')} bind:value={() => (typing ? OTHER : value), choose} {options} error={typing ? undefined : error} />
  {#if typing}<TextField label={t('name')} help={t('help')} bind:value mono maxlength={200} autocomplete="off" autocapitalize="off" spellcheck={false} required {error} />{/if}
</div>
