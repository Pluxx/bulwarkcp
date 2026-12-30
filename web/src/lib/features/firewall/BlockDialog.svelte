<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { viaTunnel } from '#lib/features/system/queries.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextArea from '#lib/ui/TextArea.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { countryName, findCountries } from './countries.ts';
  import { looksLikeNetwork, parseSources } from './rules.ts';

  const t = messages('firewall.block', {
    title: 'Block countries and networks', countries: 'Countries', search: 'Find a country', found: 'one country|{count} countries', nothing: 'No country has this name.', chosen: 'Blocked: {names}', noneChosen: 'No country is chosen.',
    countriesHelp: 'Uses the public list of the address registries, loaded again every week. It says where a network is registered, which is not always where the person is; a VPN gets around it.',
    networks: 'Networks', networksHelp: 'IP addresses or networks such as 203.0.113.0/24, one per line.', allow: 'Exceptions', allowHelp: 'These are never blocked, for example your office or a payment provider.', bad: '{address} is not an IP address or network.',
    web: 'Also block websites and panel', webHelp: 'Otherwise SSH and all other ports are blocked, and websites stay open.',
    webWarning: 'Certificates of your sites may not renew: Let’s Encrypt checks them from several countries, the USA among them. Search engines and payment services can also be shut out.',
    tunnel: 'You are connected through an SSH tunnel, so the panel does not know your address and cannot refuse a change that shuts you out. Add your address to the exceptions.',
    save: 'Save', cancel: 'Cancel',
  });
  let { blocks, onclose }: { blocks: Schemas['Blocks']; onclose: () => void } = $props();
  // svelte-ignore state_referenced_locally
  const draft = $state({ countries: [...blocks.countries], networks: blocks.networks.join('\n'), allow: blocks.allow.join('\n'), web: blocks.web });
  let search = $state('');
  const found = $derived(findCountries(search));

  // Not bind:group: it forgets chosen countries that the search hides.
  const toggle = (code: string) => (draft.countries = draft.countries.includes(code) ? draft.countries.filter((other) => other !== code) : [...draft.countries, code]);

  const form = new Form(async () => {
    const [networks, allow] = [parseSources(draft.networks), parseSources(draft.allow)];
    const wrong = (list: string[]) => {
      const address = list.find((text) => !looksLikeNetwork(text));
      return address && t('bad', { address });
    };
    if (!form.check({ networks: wrong(networks), allow: wrong(allow) })) return;
    await startJob(ok(api.PUT('/firewall/blocks', { body: { countries: draft.countries, networks, allow, web: draft.web } })));
    onclose();
  }, ['countries', 'networks', 'allow']);
</script>

<Dialog title={t('title')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <fieldset class="grid gap-2">
      <legend class="label">{t('countries')}</legend>
      <p class="text-xs text-muted">{t('countriesHelp')}</p>
      <TextField label={t('search')} type="search" bind:value={search} autocomplete="off" />
      <p class="sr-only" role="status">{search ? t('found', { count: found.length }) : ''}</p>
      <!-- Focusable, so the keyboard can scroll it too. -->
      <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
      <div class="grid h-44 content-start gap-x-4 overflow-y-auto rounded-md border border-border px-3 py-1 sm:grid-cols-2" tabindex="0" role="group" aria-label={t('countries')}>
        {#each found as { code, name } (code)}
          <label class="flex min-h-7 items-center gap-2 text-[13px]"><input type="checkbox" class="checkbox" checked={draft.countries.includes(code)} onchange={() => toggle(code)} />{name}</label>
        {:else}<p class="py-2 text-[13px] text-muted">{t('nothing')}</p>{/each}
      </div>
      <p class="text-[13px]">{draft.countries.length ? t('chosen', { names: draft.countries.map(countryName).join(', ') }) : t('noneChosen')}</p>
      {#if form.field('countries')}<Notice type="error">{form.field('countries')}</Notice>{/if}
    </fieldset>
    <TextArea label={t('networks')} help={t('networksHelp')} bind:value={draft.networks} mono autocomplete="off" spellcheck={false} error={form.field('networks')} />
    <TextArea label={t('allow')} help={t('allowHelp')} bind:value={draft.allow} mono autocomplete="off" spellcheck={false} error={form.field('allow')} />
    <Checkbox label={t('web')} help={t('webHelp')} bind:checked={draft.web} />
    {#if viaTunnel()}<Notice type="warning">{t('tunnel')}</Notice>{/if}
    {#if draft.web}<Notice type="warning">{t('webWarning')}</Notice>{/if}
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('save')} busy={form.busy} />
  {/snippet}
</Dialog>
