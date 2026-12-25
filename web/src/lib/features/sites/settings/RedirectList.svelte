<script lang="ts">
  import { tick } from 'svelte';
  import type { Schemas } from '#lib/api/types.ts';
  import DraftBox from '#lib/features/assistant/DraftBox.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Select from '#lib/ui/Select.svelte';
  import TextField from '#lib/ui/TextField.svelte';

  const t = messages('sites.redirects', {
    from: 'Old address', to: 'New address', kind: 'Kind', permanent: 'Permanent (301)', temporary: 'Temporary (302)', temporaryKeep: 'Temporary, keeps form data (307)', permanentKeep: 'Permanent, keeps form data (308)',
    none: 'No redirects yet.', add: 'Add redirect', remove: 'Remove the redirect of {from}', removeEmpty: 'Remove this redirect', more: 'Show all {count} redirects',
  });
  let { redirects = $bindable(), error }: { redirects: Schemas['Redirect'][]; error: (name: string) => string | undefined } = $props();
  const KINDS = [{ value: 301, label: t('permanent') }, { value: 302, label: t('temporary') }, { value: 308, label: t('permanentKeep') }, { value: 307, label: t('temporaryKeep') }];
  /** Up to 500 are possible; most people only come to add one. */
  const FIRST = 25;
  let all = $state(false);
  let box: HTMLElement;
  let button: HTMLButtonElement;
  const wrong = $derived(redirects.some((_, i) => error(`redirects.${i}.from`) || error(`redirects.${i}.to`)));
  const shown = $derived(all || wrong ? redirects : redirects.slice(0, FIRST));

  async function add() {
    all = true;
    redirects.push({ from: '', to: '', code: 301 });
    await tick();
    box.querySelector<HTMLElement>('li:last-child input')?.focus();
  }
  function fill(value: string) {
    all = true;
    redirects.push(...(JSON.parse(value) as Schemas['Redirect'][]));
  }
  function remove(index: number) {
    redirects.splice(index, 1);
    button.focus();
  }
</script>

<div class="p-4" bind:this={box}>
  <div class="mb-3 empty:hidden"><DraftBox kind="redirects" onvalue={fill} /></div>
  {#if redirects.length === 0}<p class="mb-3 text-[13px] text-muted">{t('none')}</p>{/if}
  <ul class="grid gap-3">
    {#each shown as redirect, i (redirect)}
      <li class="grid items-start gap-2 max-md:border max-md:border-border max-md:p-3 md:grid-cols-[1fr_1fr_13rem_auto]">
        <TextField label={t('from')} bind:value={redirect.from} placeholder="/old-page" mono maxlength={500} autocomplete="off" autocapitalize="off" spellcheck={false} error={error(`redirects.${i}.from`)} />
        <TextField label={t('to')} bind:value={redirect.to} placeholder="/new-page" mono maxlength={1000} autocomplete="off" autocapitalize="off" spellcheck={false} error={error(`redirects.${i}.to`)} />
        <Select label={t('kind')} bind:value={redirect.code} options={KINDS} />
        {const name = $derived(redirect.from ? t('remove', { from: redirect.from }) : t('removeEmpty'))}
        <button type="button" class="btn btn-ghost btn-icon max-md:justify-self-end md:mt-[1.55rem]" aria-label={name} title={name} onclick={() => remove(i)}><Icon name="trash" /></button>
      </li>
    {/each}
  </ul>
  <div class="flex flex-wrap gap-2 {redirects.length ? 'mt-3' : ''}">
    <button type="button" class="btn btn-sm" bind:this={button} onclick={add}><Icon name="plus" />{t('add')}</button>
    {#if shown.length < redirects.length}<button type="button" class="btn btn-ghost btn-sm" onclick={() => (all = true)}>{t('more', { count: redirects.length })}</button>{/if}
  </div>
</div>
