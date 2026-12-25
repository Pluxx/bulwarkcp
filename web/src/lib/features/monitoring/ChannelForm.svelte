<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import PasswordField from '#lib/ui/PasswordField.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { FIELDS, KINDS, type Channel } from './channels.ts';
  import { kindName, severityName } from './texts.ts';

  const t = messages('channels.form', {
    add: 'Add channel', edit: 'Change channel', name: 'Name', noName: 'Enter a name.', kind: 'Send by', severity: 'Which alerts', enabled: 'Send alerts to this channel', cancel: 'Cancel', save: 'Save channel', saved: 'Channel saved. Send a test to be sure it works.',
    keep: 'Keep the stored connection details', keepHelp: 'They are not shown again. To change one of them, enter all of them anew.', missing: 'Fill in this field.',
    third: 'Titles and texts of alerts, such as domain names, are sent to this service.',
  });
  const label = messages('channels.fields', {
    to: 'To', from: 'From', host: 'Mail server', port: 'Port', username: 'User name', password: 'Password', topic: 'Topic', url: 'Address', token: 'Token', chat_id: 'Chat ID', secret: 'Signing secret',
  });
  const help = messages('channels.help', {
    'email.to': 'Up to 20 addresses, separated by commas.', 'email.port': 'Optional, usually 465 or 587.', 'email.username': 'Leave empty if the mail server needs no sign-in.',
    'ntfy.topic': 'Whoever knows the topic can read the alerts, so choose one that can’t be guessed.', 'ntfy.url': 'Optional, for your own server. Empty means https://ntfy.sh.', 'ntfy.token': 'Optional, for protected topics.',
    'telegram.token': 'BotFather shows it when you create a bot.', 'telegram.chat_id': 'The number of the chat, or the @name of a channel.',
    'slack.url': 'The address of an incoming webhook, https://hooks.slack.com/…', 'discord.url': 'Channel settings, Integrations, Webhooks, Copy URL.',
    'webhook.url': 'Gets a POST with JSON for every alert. Must start with https://.', 'webhook.secret': 'Optional. Signs the message in the header X-Signature-256.',
  });
  let { channel, onclose }: { channel: Channel | undefined; onclose: () => void } = $props();
  // svelte-ignore state_referenced_locally
  let input = $state({ name: channel?.name ?? '', kind: channel?.kind ?? 'email', min_severity: channel?.min_severity ?? 'warning', enabled: channel?.enabled ?? true });
  let config = $state<Record<string, string>>({});
  // svelte-ignore state_referenced_locally
  let keep = $state(channel !== undefined);
  const keeping = $derived(keep && input.kind === channel?.kind);
  const helpOf = (name: string) => {
    const key = `${input.kind}.${name}` as Parameters<typeof help>[0];
    return help(key) || undefined;
  };

  const form = new Form(async () => {
    const wanted = keeping ? [] : FIELDS[input.kind];
    const missing = wanted.filter((field) => field.required && !config[field.name]?.trim()).map((field) => [field.name, t('missing')]);
    if (!form.check({ name: !input.name.trim() && t('noName'), ...Object.fromEntries(missing) })) return;
    const body = { ...input, name: input.name.trim(), config: Object.fromEntries(wanted.flatMap(({ name }) => (config[name]?.trim() ? [[name, config[name].trim()]] : []))) };
    await ok(channel ? api.PUT('/channels/{id}', { params: { path: { id: channel.id } }, body }) : api.POST('/channels', { body }));
    await queryClient.invalidateQueries({ queryKey: keys.channels });
    toast(t('saved'), { type: 'success' });
    onclose();
  }, ['name', 'kind', 'min_severity', ...Object.values(FIELDS).flat().map((field) => field.name)]);
</script>

<Dialog title={channel ? t('edit') : t('add')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <TextField label={t('name')} bind:value={input.name} maxlength={60} autocomplete="off" required error={form.field('name')} />
    <div class="grid gap-4 sm:grid-cols-2">
      <Select label={t('kind')} bind:value={input.kind} options={KINDS.map((value) => ({ value, label: kindName(value) }))} error={form.field('kind')} />
      <Select label={t('severity')} bind:value={input.min_severity} options={(['info', 'warning', 'critical'] as const).map((value) => ({ value, label: severityName(value) }))} error={form.field('min_severity')} />
    </div>
    {#if channel && input.kind === channel.kind}<Checkbox label={t('keep')} help={t('keepHelp')} bind:checked={keep} />{/if}
    {#if !keeping}
      {#each FIELDS[input.kind] as { name, required, secret } (`${input.kind}.${name}`)}
        {#if secret}
          <PasswordField label={label(name as 'token')} {name} autocomplete="off" {required} help={helpOf(name)} bind:value={() => config[name] ?? '', (value) => (config[name] = value)} error={form.field(name)} />
        {:else}
          <TextField label={label(name as 'to')} {name} autocomplete="off" autocapitalize="off" spellcheck={false} {required} help={helpOf(name)} bind:value={() => config[name] ?? '', (value) => (config[name] = String(value ?? ''))} error={form.field(name)} />
        {/if}
      {/each}
    {/if}
    {#if input.kind !== 'email' && input.kind !== 'webhook'}<p class="text-xs text-muted">{t('third')}</p>{/if}
    <Checkbox label={t('enabled')} bind:checked={input.enabled} />
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('save')} busy={form.busy} />
  {/snippet}
</Dialog>
