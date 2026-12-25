<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import DraftBox from '#lib/features/assistant/DraftBox.svelte';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextArea from '#lib/ui/TextArea.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { looksLikeNetwork, parseSources, type Rule } from './rules.ts';

  const t = messages('firewall.rule', {
    add: 'Open a port', edit: 'Change rule', comment: 'What is it for?', commentHelp: 'Letters, digits and . _ : / ( ) -', commentBad: 'Use only plain letters, digits, spaces and . _ : / ( ) -', port: 'Port', portEnd: 'Last port', portEndHelp: 'Only for a range', portBad: 'Enter a port from 1 to 65535.', rangeBad: 'The last port must be higher than the first one.',
    protocol: 'Protocol', who: 'Who may connect?', everyone: 'Everyone', some: 'Only these addresses', sources: 'Addresses', sourcesHelp: 'IP addresses or networks such as 203.0.113.0/24, one per line.', sourcesBad: '{address} is not an IP address or network.', noSources: 'Enter at least one address.',
    rate: 'New connections per minute', rateHelp: 'Limit for each address. 0 means no limit.', rateBad: 'Enter 0 to 100,000.', enabled: 'Rule is on', save: 'Save rule', cancel: 'Cancel', later: 'The rule takes effect when you apply the changes.',
  });
  let { rule, onclose }: { rule?: Rule; onclose: () => void } = $props();
  // svelte-ignore state_referenced_locally
  const draft = $state({ comment: rule?.comment ?? '', port: (rule?.port ?? null) as number | null, portEnd: (rule?.port_end || null) as number | null, protocol: rule?.protocol ?? ('tcp' as const), limited: Boolean(rule?.sources.length), sources: rule?.sources.join('\n') ?? '', rate: (rule?.rate_per_minute ?? 0) as number | null, enabled: rule?.enabled ?? true });
  function fill(value: string) {
    const made = JSON.parse(value) as Omit<Rule, 'id'>;
    Object.assign(draft, { comment: made.comment, port: made.port, portEnd: made.port_end || null, protocol: made.protocol, limited: made.sources.length > 0, sources: made.sources.join('\n'), rate: made.rate_per_minute, enabled: made.enabled });
  }
  const isPort = (port: number | null) => port !== null && Number.isInteger(port) && port >= 1 && port <= 65535;

  const form = new Form(async () => {
    const sources = draft.limited ? parseSources(draft.sources) : [];
    const bad = sources.find((source) => !looksLikeNetwork(source));
    const rate = draft.rate ?? 0;
    if (!form.check({
      comment: !/^[A-Za-z0-9 ._:/()-]*$/.test(draft.comment.trim()) && t('commentBad'),
      port: !isPort(draft.port) && t('portBad'),
      port_end: draft.portEnd !== null && ((!isPort(draft.portEnd) && t('portBad')) || (draft.portEnd <= (draft.port ?? 0) && t('rangeBad'))),
      sources: draft.limited && ((!sources.length && t('noSources')) || (bad && t('sourcesBad', { address: bad }))),
      rate_per_minute: (rate < 0 || rate > 100_000 || !Number.isInteger(rate)) && t('rateBad'),
    })) return;
    const body = { port: draft.port!, port_end: draft.portEnd ?? 0, protocol: draft.protocol, sources, rate_per_minute: rate, comment: draft.comment.trim(), enabled: draft.enabled };
    if (rule) await ok(api.PUT('/firewall/rules/{id}', { params: { path: { id: rule.id } }, body }));
    else await ok(api.POST('/firewall/rules', { body }));
    await queryClient.invalidateQueries({ queryKey: keys.firewall });
    onclose();
  }, ['comment', 'port', 'port_end', 'protocol', 'sources', 'rate_per_minute']);
</script>

<Dialog title={rule ? t('edit') : t('add')} size="sm" {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    {#if !rule}<DraftBox kind="firewall" onvalue={fill} />{/if}
    <TextField label={t('comment')} help={t('commentHelp')} bind:value={draft.comment} maxlength={80} autocomplete="off" error={form.field('comment')} />
    <div class="grid grid-cols-2 items-start gap-3 sm:grid-cols-3">
      <TextField label={t('port')} type="number" min="1" max="65535" bind:value={draft.port} mono required error={form.field('port')} />
      <TextField label={t('portEnd')} help={t('portEndHelp')} type="number" min="1" max="65535" bind:value={draft.portEnd} mono error={form.field('port_end')} />
      <Select label={t('protocol')} bind:value={draft.protocol} options={[{ value: 'tcp', label: 'TCP' }, { value: 'udp', label: 'UDP' }]} error={form.field('protocol')} />
    </div>
    <fieldset>
      <legend class="label">{t('who')}</legend>
      <div class="flex flex-wrap gap-x-6 gap-y-1">
        {#each [[false, t('everyone')], [true, t('some')]] as const as [value, label] (label)}
          <label class="flex min-h-7 items-center gap-2 text-[13px]"><input type="radio" class="checkbox" name="who" {value} bind:group={draft.limited} />{label}</label>
        {/each}
      </div>
    </fieldset>
    {#if draft.limited}
      <TextArea label={t('sources')} help={t('sourcesHelp')} bind:value={draft.sources} mono autocomplete="off" spellcheck={false} required error={form.field('sources')} />
    {/if}
    <TextField label={t('rate')} help={t('rateHelp')} type="number" min="0" max="100000" bind:value={draft.rate} class="max-w-56" error={form.field('rate_per_minute')} />
    <Checkbox label={t('enabled')} bind:checked={draft.enabled} />
    <p class="text-xs text-muted">{t('later')}</p>
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('save')} busy={form.busy} />
  {/snippet}
</Dialog>
