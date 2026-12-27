<script lang="ts">
  import { tick } from 'svelte';
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Select from '#lib/ui/Select.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { ERROR_CODES } from './form.ts';

  const t = messages('sites.errorPages', {
    none: 'Visitors see the plain message of the web server.', code: 'Error', path: 'File', help: 'An HTML file below the public folder', open: 'These files are public, even if the site has a password.', add: 'Add error page', remove: 'Remove the page for {code}',
    c403: '403: not allowed', c404: '404: not found', c500: '500: error in the site', c502: '502: PHP does not answer', c503: '503: not available', c504: '504: PHP took too long',
  });
  let { pages = $bindable(), error }: { pages: Schemas['ErrorPage'][]; error: (name: string) => string | undefined } = $props();
  const free = $derived(ERROR_CODES.find((code) => !pages.some((page) => page.code === code)));
  let box: HTMLElement;

  async function add() {
    pages.push({ code: free!, path: '' });
    await tick();
    box.querySelector<HTMLElement>('li:last-child input')?.focus();
  }
  async function remove(index: number) {
    pages.splice(index, 1);
    await tick(); // with six pages there is no button to add one
    box.querySelector<HTMLElement>('[data-add]')?.focus();
  }
</script>

<div class="p-4" bind:this={box}>
  {#if pages.length === 0}<p class="mb-3 text-[13px] text-muted">{t('none')}</p>{/if}
  <ul class="grid gap-3">
    {#each pages as page, i (page)}
      <li class="grid items-start gap-2 max-md:border max-md:border-border max-md:p-3 md:grid-cols-[15rem_1fr_auto]">
        <Select label={t('code')} bind:value={page.code} options={ERROR_CODES.map((value) => ({ value, label: t(`c${value}`) }))} error={error(`error_pages.${i}.code`)} />
        <TextField label={t('path')} help={t('help')} bind:value={page.path} placeholder="/{page.code}.html" mono maxlength={500} autocomplete="off" autocapitalize="off" spellcheck={false} error={error(`error_pages.${i}.path`)} />
        <button type="button" class="btn btn-ghost btn-icon max-md:justify-self-end md:mt-[1.55rem]" aria-label={t('remove', { code: String(page.code) })} title={t('remove', { code: String(page.code) })} onclick={() => remove(i)}><Icon name="trash" /></button>
      </li>
    {/each}
  </ul>
  {#if pages.length}<p class="mt-3 text-[13px] text-muted">{t('open')}</p>{/if}
  {#if free}<button type="button" data-add class="btn btn-sm {pages.length ? 'mt-3' : ''}" onclick={add}><Icon name="plus" />{t('add')}</button>{/if}
  {#if error('error_pages')}<p class="mt-2 text-xs text-danger" role="alert">{error('error_pages')}</p>{/if}
</div>
