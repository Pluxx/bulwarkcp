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
  import AmountField from '#lib/ui/AmountField.svelte';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { ALERT_AFTER, intervalsWith, kindName, kindOf, KINDS, looksRight, WARN_DAYS, type Kind, type Options } from './uptime.ts';

  const t = messages('uptime.form', {
    add: 'Add uptime check', edit: 'Change uptime check', kind: 'What is checked?', url: 'Address', urlHelp: 'A public page, such as https://shop.example.com/. Ports 80 and 443 only.', noUrl: 'Enter the full address with https://.',
    tcp: 'Host and port', tcpHelp: 'Such as mail.example.com:993. The check fails if the port doesn’t accept a connection.', noTcp: 'Enter a host and a port, such as mail.example.com:993.', certificate: 'Host', certificateHelp: 'Such as shop.example.com, or with a port: mail.example.com:993. The check fails if the certificate isn’t valid.', noCertificate: 'Enter a host, such as shop.example.com.',
    file: 'Path of the file', fileHelp: 'Inside the site’s files, such as var/backup.sql.gz. The check fails if the file is missing.', noFile: 'Enter a path inside the site’s files, without a leading slash.',
    days: 'Warn before it ends (days)', badDays: 'Enter 1 to 90 days.', age: 'Alert when it is older than', ageHelp: 'Optional. For files that are written regularly.', min: 'Alert when it is smaller than', max: 'Alert when it is larger than', optional: 'Optional.', unit: 'Unit: {name}', minutes: 'Minutes', hours: 'Hours', daysUnit: 'Days', badAmount: 'Enter a number above 0, or nothing.', badRange: 'This has to be more than the smallest size.',
    after: 'Alert after', afterValue: 'the first failure|{count} failures in a row', keyword: 'Text to look for', keywordHelp: 'Optional. The check fails if the page doesn’t contain it.', interval: 'Check every', site: 'Site', noSite: 'No site', choose: 'Choose a site', siteHelp: 'People with access to the site see the check and its alerts.', needSite: 'Choose the site this check belongs to.',
    enabled: 'Check regularly', cancel: 'Cancel', save: 'Save check', saved: 'Uptime check saved',
  });
  let { check, site: wanted, onclose }: { check: Schemas['UptimeCheck'] | undefined; /** Filled in for a new check. */ site?: Schemas['SiteSummary']; onclose: () => void } = $props();
  const sites = createQuery(() => sitesOptions());
  // svelte-ignore state_referenced_locally
  let kind = $state<Kind>(check ? kindOf(check) : 'http');
  // svelte-ignore state_referenced_locally
  let input = $state({ url: check?.url ?? (wanted ? `${wanted.tls === 'none' ? 'http' : 'https'}://${wanted.domain.replace(/^\*\./, '')}/` : 'https://'), keyword: check?.keyword ?? '', interval_s: check?.interval_s ?? 300, alert_after: check?.alert_after ?? ALERT_AFTER, enabled: check?.enabled ?? true, site: check?.site_id ?? wanted?.id ?? 0 });
  // svelte-ignore state_referenced_locally
  let options = $state<Options>({ warn_days: WARN_DAYS, ...check?.options });

  const MINUTES = [{ size: 1, label: t('minutes') }, { size: 60, label: t('hours') }, { size: 1440, label: t('daysUnit') }];
  const SIZES = ['KiB', 'MiB', 'GiB'].map((label, i) => ({ size: 1024 ** (i + 1), label }));
  const LABELS = { http: 'url', tcp: 'tcp', certificate: 'certificate', file: 'file' } as const;
  const HELP = { http: 'urlHelp', tcp: 'tcpHelp', certificate: 'certificateHelp', file: 'fileHelp' } as const;
  const MISSING = { http: 'noUrl', tcp: 'noTcp', certificate: 'noCertificate', file: 'noFile' } as const;

  /** The host stays where the next kind can use it. */
  function choose(next: Kind) {
    const host = /^(?:https?:\/\/)?([^/\s:]+\.[^/\s:]+)/.exec(kind === 'file' ? '' : input.url.trim())?.[1] ?? '';
    input.url = { http: `https://${host && `${host}/`}`, tcp: host && `${host}:443`, certificate: host, file: '' }[next];
    input.interval_s = KINDS[next].interval_s;
    kind = next;
    form.check({});
  }
  const chosenOptions = (): Options | undefined => {
    if (kind === 'certificate') return { warn_days: options.warn_days };
    if (kind !== 'file') return undefined;
    const { max_age_minutes, min_bytes, max_bytes } = options;
    return { ...(max_age_minutes !== undefined && { max_age_minutes }), ...(min_bytes !== undefined && { min_bytes }), ...(max_bytes !== undefined && { max_bytes }) };
  };
  const badAmount = (value: number | undefined) => value !== undefined && !(value >= 1) && t('badAmount');

  const form = new Form(async () => {
    const { site, ...rest } = input;
    const url = rest.url.trim();
    const { warn_days: days = 0, max_age_minutes: age, min_bytes: min, max_bytes: max } = options;
    if (!form.check({
      url: !looksRight(kind, url) && t(MISSING[kind]), site_id: !site && (kind === 'file' || !can('admin')) && t('needSite'),
      'options.warn_days': kind === 'certificate' && !(Number.isInteger(days) && days >= 1 && days <= 90) && t('badDays'),
      ...(kind === 'file' && { 'options.max_age_minutes': badAmount(age), 'options.min_bytes': badAmount(min), 'options.max_bytes': badAmount(max) || (min !== undefined && max !== undefined && max <= min && t('badRange')) }),
    })) return;
    const chosen = chosenOptions();
    const body = { ...rest, kind, url, keyword: kind === 'http' ? rest.keyword : '', ...(chosen && { options: chosen }), ...(site && { site_id: site }) };
    await ok(check ? api.PUT('/uptime/{id}', { params: { path: { id: check.id } }, body }) : api.POST('/uptime', { body }));
    await queryClient.invalidateQueries({ queryKey: keys.uptime });
    toast(t('saved'), { type: 'success' });
    onclose();
  }, ['url', 'keyword', 'interval_s', 'alert_after', 'site_id', 'options.warn_days', 'options.max_age_minutes', 'options.min_bytes', 'options.max_bytes']);
</script>

<Dialog title={check ? t('edit') : t('add')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    {#if check}<p class="flex items-center gap-1.5 text-[13px] text-muted"><Icon name={KINDS[kind].icon} />{kindName(kind)}</p>
    {:else}<Select label={t('kind')} bind:value={() => kind, choose} options={(Object.keys(KINDS) as Kind[]).map((value) => ({ value, label: kindName(value) }))} />{/if}
    <TextField label={t(LABELS[kind])} type={kind === 'http' ? 'url' : 'text'} bind:value={input.url} help={t(HELP[kind])} mono={kind === 'file'} maxlength={1000} autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('url')} />
    {#if kind === 'http'}
      <TextField label={t('keyword')} bind:value={input.keyword} help={t('keywordHelp')} maxlength={200} autocomplete="off" error={form.field('keyword')} />
    {:else if kind === 'certificate'}
      <TextField label={t('days')} type="number" min={1} max={90} step="1" inputmode="numeric" bind:value={options.warn_days} class="sm:max-w-56" required error={form.field('options.warn_days')} />
    {:else if kind === 'file'}
      <AmountField label={t('age')} help={t('ageHelp')} units={MINUTES} unitLabel={t('unit', { name: t('age') })} bind:value={options.max_age_minutes} error={form.field('options.max_age_minutes')} />
      <div class="grid gap-4 sm:grid-cols-2">
        <AmountField label={t('min')} help={t('optional')} units={SIZES} unitLabel={t('unit', { name: t('min') })} bind:value={options.min_bytes} error={form.field('options.min_bytes')} />
        <AmountField label={t('max')} help={t('optional')} units={SIZES} unitLabel={t('unit', { name: t('max') })} bind:value={options.max_bytes} error={form.field('options.max_bytes')} />
      </div>
    {/if}
    <div class="grid gap-4 sm:grid-cols-2">
      <Select label={t('interval')} bind:value={input.interval_s} options={intervalsWith(input.interval_s).map((value) => ({ value, label: period(value) }))} error={form.field('interval_s')} />
      <Select label={t('after')} bind:value={input.alert_after} options={Array.from({ length: 10 }, (_, i) => ({ value: i + 1, label: t('afterValue', { count: i + 1 }) }))} error={form.field('alert_after')} />
    </div>
    <Select
      label={t('site')} bind:value={input.site} help={t('siteHelp')} error={form.field('site_id')} required={kind === 'file'}
      options={[{ value: 0, label: can('admin') && kind !== 'file' ? t('noSite') : t('choose') }, ...(sites.data ?? []).map(({ id, domain }) => ({ value: id, label: domain }))]}
    />
    <Checkbox label={t('enabled')} bind:checked={input.enabled} />
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('save')} busy={form.busy} />
  {/snippet}
</Dialog>
