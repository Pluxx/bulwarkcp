<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { tick } from 'svelte';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { jobOver, startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import PasswordField from '#lib/ui/PasswordField.svelte';
  import Section from '#lib/ui/Section.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import Switch from '#lib/ui/Switch.svelte';
  import Time from '#lib/ui/Time.svelte';
  import HoleList from './HoleList.svelte';

  const t = messages('security.wordpress', {
    title: 'Known holes in WordPress', about: 'Once a day, the panel compares WordPress, its plugins and its themes on every site with the list of known holes from Wordfence.',
    sends: 'For this, the panel downloads the whole list. Wordfence gets your key and the address of this server, but no names of sites, plugins or themes.',
    source: 'Data source: Wordfence Intelligence.', license: 'License of the data',
    toggle: 'Look for known holes in WordPress once a day', check: 'Check now', checked: 'Last check:', never: 'Not checked yet.', none: 'No WordPress site has been checked yet.', subject: 'Plugin or theme',
    fine: 'No known holes in one plugin or theme.|No known holes in {count} plugins and themes.', unchecked: 'Nothing on this site could be checked.', update: 'To close them, install the updates on the page of the site. Delete a plugin that gets no update.',
    key: 'Wordfence key', keySet: 'Wordfence key: set', replace: 'Replace key', remove: 'Remove key', removeTitle: 'Remove the Wordfence key?', removeBody: 'The check stops, and its results are deleted.', cancel: 'Cancel', keyHelp: 'It is stored encrypted and never shown again.', noKey: 'Enter the key.', save: 'Save key', start: 'Save and switch on',
    where: 'The key is free: create an account on wordfence.com, then a key for the vulnerability data feed under Integrations.', guide: 'Instructions from Wordfence', newTab: '(opens in a new tab)', needsKey: 'This check is off. An admin can switch it on with a free key from Wordfence.',
  });
  const GUIDE = 'https://www.wordfence.com/help/wordfence-intelligence/v3-accessing-and-consuming-the-vulnerability-data-feed/';

  const query = createQuery(() => ({ queryKey: keys.wordpressHoles, queryFn: () => ok(api.GET('/security/wordpress-holes')) }));
  const refresh = () => queryClient.invalidateQueries({ queryKey: keys.security });
  const mayChange = allowed('setWordPressHoles');
  let busy = $state(false);
  let replacing = $state(false);
  let key = $state('');
  let replaceButton = $state<HTMLElement>();

  async function run(action: () => Promise<unknown>) {
    busy = true;
    await attempt(async () => { await action(); await refresh(); });
    busy = false;
  }
  const toggle = (enabled: boolean) => run(() => ok(api.PUT('/security/wordpress-holes', { body: { enabled } })));
  const check = () => run(async () => jobOver(await startJob(ok(api.POST('/security/wordpress-holes')))));

  async function removeKey() {
    if (await confirmAction({ title: t('removeTitle'), body: t('removeBody'), action: t('remove'), danger: true })) await run(() => ok(api.PUT('/security/wordpress-holes', { body: { enabled: false, key: '' } })));
  }

  /** The button that opened the form is back, and gets the focus. */
  async function closeForm() {
    replacing = false;
    key = '';
    form.clear();
    await tick();
    replaceButton?.focus();
  }
  const form = new Form(async () => {
    if (!form.check({ key: !key.trim() && t('noKey') })) return;
    // The first key switches the check on; a new one leaves it as it is.
    await ok(api.PUT('/security/wordpress-holes', { body: { enabled: query.data?.key_set ? query.data.enabled : true, key: key.trim() } }));
    await refresh();
    await closeForm();
  }, ['key']);
</script>

<div id="wordpress-holes" class="scroll-mt-20">
<Load {query} rows={3}>
  {#snippet children({ enabled, key_set, checked_at, sites, notices = [] })}
    <Section title={t('title')}>
      {#snippet actions()}
        {#if enabled && key_set && allowed('checkWordPressHoles')}<button type="button" class="btn btn-sm" disabled={busy} onclick={check}><Icon name={busy ? 'loader' : 'refresh'} class={busy ? 'spin' : ''} />{t('check')}</button>{/if}
        {#if mayChange && key_set}<Switch label={t('toggle')} checked={enabled} disabled={busy} onchange={toggle} />{/if}
      {/snippet}
      <div class="grid gap-4 p-4">
        <div class="grid max-w-2xl gap-2 text-[13px] text-muted"><p>{t('about')}</p><p>{t('sends')}</p></div>
        {#if mayChange && (!key_set || replacing)}
          <form class="grid max-w-md gap-3" novalidate onsubmit={form.submit}>
            {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
            <p class="text-[13px]">{t('where')} <a class="link" href={GUIDE} target="_blank" rel="noopener noreferrer">{t('guide')} <span class="sr-only">{t('newTab')}</span></a></p>
            <PasswordField label={t('key')} name="wordfence-key" autocomplete="off" help={t('keyHelp')} bind:value={key} error={form.field('key')} />
            <div class="flex flex-wrap gap-2">
              <SubmitButton label={t(key_set ? 'save' : 'start')} busy={form.busy} />
              {#if key_set}<button type="button" class="btn" onclick={closeForm}>{t('cancel')}</button>{/if}
            </div>
          </form>
        {:else if key_set}
          <div class="flex flex-wrap items-center gap-x-4 gap-y-2 text-[13px]">
            <p class="flex items-center gap-1.5"><Icon name="key" class="text-muted" />{t('keySet')}</p>
            {#if mayChange}<button type="button" class="btn btn-sm" bind:this={replaceButton} onclick={() => (replacing = true)}>{t('replace')}</button><button type="button" class="btn btn-sm" disabled={busy} onclick={removeKey}>{t('remove')}</button>{/if}
            {#if enabled}<p class="text-muted">{#if checked_at}{t('checked')} <Time at={checked_at} />{:else}{t('never')}{/if}</p>{/if}
          </div>
        {:else}<p class="text-[13px]">{t('needsKey')}</p>{/if}
        {#if enabled && key_set}
          {#if checked_at && !sites.length}<p class="text-[13px]">{t('none')}</p>{/if}
          {#if sites.some(({ holes }) => holes.length)}<p class="max-w-2xl text-[13px]">{t('update')}</p>{/if}
          <HoleList title={t('title')} {sites} subject={t('subject')} fine={(count) => t('fine', { count })} unchecked={t('unchecked')} />
        {/if}
        <p class="text-xs text-muted">{t('source')} {#each notices as { notice, link } (notice)}{#if link}<a class="link" href={link} target="_blank" rel="noopener noreferrer">{notice} <span class="sr-only">{t('newTab')}</span></a>{:else}{notice}{/if}{' '}{/each}</p>
        {#if notices.some(({ license }) => license)}<details class="text-xs text-muted"><summary>{t('license')}</summary>{#each notices as { license } (license)}<p class="mt-1 max-w-prose">{license}</p>{/each}</details>{/if}
      </div>
    </Section>
  {/snippet}
</Load>
</div>
