<script lang="ts">
  import { untrack } from 'svelte';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import PasswordField from '#lib/ui/PasswordField.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { cleanAddress, keyPage, saveProvider, type AiProvider } from './providers.ts';

  const t = messages('ai.provider', {
    key: 'API key', keyHelp: 'Stored encrypted and never shown again.', keepHelp: 'A key is stored. Leave this empty to keep it.', optional: 'Only if your server asks for one. Stored encrypted.', noKey: 'Enter an API key.', page: 'Create a key at {name}', newTab: '(opens in a new tab)',
    region: 'Region', usual: 'Usual address', address: 'Address of the server', addressHelp: 'https, or an IP address in your own network. Example: http://10.0.0.5:11434', noAddress: 'Enter the address of the server.', format: 'Format', formatHelp: 'What the server speaks. Ollama knows both.',
    withdraws: 'Saving withdraws the consent for this provider, because the data then goes to another place. Give it again afterwards.', dropsKey: 'The stored key is deleted, because it belongs to the old address.', save: 'Save provider', cancel: 'Cancel', saved: 'Provider saved',
  });
  /** Key, region and address of one provider. The stored key is never read, only replaced. */
  let { provider, onclose }: { provider: AiProvider; onclose: () => void } = $props();
  const start = untrack(() => provider);
  let input = $state({ key: '', region: start.region, address: start.base_url, format: start.format || (start.formats[0]?.id ?? '') });
  const moved = $derived(provider.own ? cleanAddress(input.address) !== provider.base_url : input.region !== provider.region);
  const dropsKey = $derived(provider.own && moved && provider.key_set && !input.key.trim());
  const keyLink = $derived(keyPage(provider));

  const form = new Form(async () => {
    const [key, address] = [input.key.trim(), cleanAddress(input.address)];
    if (!form.check({ base_url: provider.own && !address && t('noAddress'), api_key: !provider.own && !provider.key_set && !key && t('noKey') })) return;
    await saveProvider(provider.id, { ...(key && { api_key: key }), ...(provider.regions.length && { region: input.region }), ...(provider.own && { base_url: address, format: input.format }) });
    toast(t('saved'), { type: 'success' });
    onclose();
  }, ['api_key', 'region', 'base_url', 'format']);
</script>

<Dialog title={provider.name} busy={form.busy} onsubmit={form.submit} {onclose}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    {#if provider.own}
      <TextField label={t('address')} type="url" bind:value={input.address} help={t('addressHelp')} mono maxlength={300} autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('base_url')} />
      <Select label={t('format')} bind:value={input.format} help={t('formatHelp')} options={provider.formats.map(({ id, name }) => ({ value: id, label: name }))} error={form.field('format')} />
    {/if}
    {#if provider.regions.length}
      <Select label={t('region')} bind:value={input.region} help={provider.regions.find(({ id }) => id === input.region)?.notice} options={[{ value: '', label: t('usual') }, ...provider.regions.map(({ id, name }) => ({ value: id, label: name }))]} error={form.field('region')} />
    {/if}
    <div>
      <PasswordField label={t('key')} name="api_key" autocomplete="off" required={!provider.own && !provider.key_set} help={provider.key_set && !dropsKey ? t('keepHelp') : provider.own ? t('optional') : t('keyHelp')} bind:value={input.key} error={form.field('api_key')} />
      {#if keyLink}<p class="mt-2 text-[13px]"><a class="link" href={keyLink} target="_blank" rel="noopener noreferrer">{t('page', { name: provider.company })} <Icon name="external-link" class="inline size-3.5" /><span class="sr-only">{t('newTab')}</span></a></p>{/if}
    </div>
    <div role="status" class="empty:hidden">{#if moved && (provider.consents.length || dropsKey)}<Notice type="warning">{#if provider.consents.length}{t('withdraws')}{/if} {#if dropsKey}{t('dropsKey')}{/if}</Notice>{/if}</div>
  </div>
  {#snippet footer()}<button type="button" class="btn" disabled={form.busy} onclick={onclose}>{t('cancel')}</button><SubmitButton label={t('save')} busy={form.busy} />{/snippet}
</Dialog>
