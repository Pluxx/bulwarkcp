<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { sitesOptions } from '#lib/features/sites/queries.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { period } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { can } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { intervalsWith } from './uptime.ts';

  const t = messages('uptime.form', {
    add: 'Add uptime check', edit: 'Change uptime check', url: 'Address', urlHelp: 'A public page, such as https://shop.example.com/. Ports 80 and 443 only.', noUrl: 'Enter the full address with https://.',
    keyword: 'Text to look for', keywordHelp: 'Optional. The check fails if the page doesn’t contain it.', interval: 'Check every', site: 'Site', noSite: 'No site', choose: 'Choose a site', siteHelp: 'People with access to the site see the check and its alerts.', needSite: 'Choose the site this check belongs to.',
    enabled: 'Check regularly', cancel: 'Cancel', save: 'Save check', saved: 'Uptime check saved',
  });
  let { check, site: wanted, onclose }: { check: Schemas['UptimeCheck'] | undefined; /** Filled in for a new check. */ site?: Schemas['SiteSummary']; onclose: () => void } = $props();
  const sites = createQuery(() => sitesOptions());
  // svelte-ignore state_referenced_locally
  let input = $state({ url: check?.url ?? (wanted ? `${wanted.tls === 'none' ? 'http' : 'https'}://${wanted.domain.replace(/^\*\./, '')}/` : 'https://'), keyword: check?.keyword ?? '', interval_s: check?.interval_s ?? 300, enabled: check?.enabled ?? true, site: check?.site_id ?? wanted?.id ?? 0 });

  const form = new Form(async () => {
    const { site, ...rest } = input;
    if (!form.check({ url: !/^https?:\/\/[^/\s]+/.test(rest.url.trim()) && t('noUrl'), site_id: !site && !can('admin') && t('needSite') })) return;
    const body = { ...rest, url: rest.url.trim(), ...(site && { site_id: site }) };
    await ok(check ? api.PUT('/uptime/{id}', { params: { path: { id: check.id } }, body }) : api.POST('/uptime', { body }));
    await queryClient.invalidateQueries({ queryKey: keys.uptime });
    toast(t('saved'), { type: 'success' });
    onclose();
  }, ['url', 'keyword', 'interval_s', 'site_id']);
</script>

<Dialog title={check ? t('edit') : t('add')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <TextField label={t('url')} type="url" bind:value={input.url} help={t('urlHelp')} maxlength={1000} autocomplete="off" required error={form.field('url')} />
    <TextField label={t('keyword')} bind:value={input.keyword} help={t('keywordHelp')} maxlength={200} autocomplete="off" error={form.field('keyword')} />
    <div class="grid gap-4 sm:grid-cols-2">
      <Select label={t('interval')} bind:value={input.interval_s} options={intervalsWith(input.interval_s).map((value) => ({ value, label: period(value) }))} error={form.field('interval_s')} />
      <Select
        label={t('site')} bind:value={input.site} help={t('siteHelp')} error={form.field('site_id')}
        options={[{ value: 0, label: can('admin') ? t('noSite') : t('choose') }, ...(sites.data ?? []).map(({ id, domain }) => ({ value: id, label: domain }))]}
      />
    </div>
    <Checkbox label={t('enabled')} bind:checked={input.enabled} />
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('save')} busy={form.busy} />
  {/snippet}
</Dialog>
