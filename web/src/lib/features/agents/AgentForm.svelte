<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import SitePicker from '#lib/features/users/SitePicker.svelte';
  import { Form } from '#lib/form.svelte.ts';
  import { period } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextArea from '#lib/ui/TextArea.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { LIMITS, newPolicy, readPolicy, writePolicy, type Policy } from './policy.ts';
  import type { Agent } from './queries.ts';

  const t = messages('agents.form', {
    add: 'Add agent', edit: 'Change {name}', name: 'Name', noName: 'Enter a name.', scope: 'Sites', all: 'All sites, also new ones', some: 'Only chosen sites', pick: 'Chosen sites', noSites: 'Choose at least one site.',
    rights: 'What it may do', looks: 'It can always look at status, logs and settings of its sites. Secrets stay hidden.', files: 'Read files of its sites', filesHelp: 'Files with passwords, such as .env and wp-config.php, stay closed.', everyday: 'Everyday actions', everydayHelp: 'Restart a site, run a backup or a cron job, scan files.', change: 'Changes', changeHelp: 'Site settings, databases, certificates, deployments, updates.', destructive: 'Deleting and restoring', destructiveHelp: 'Delete a site or database, restore a backup.',
    off: 'Not allowed', ask: 'Ask me every time', run: 'On its own', limits: 'Limits', minute: 'Calls per minute', day: 'Calls per day', hour: 'Changes per hour', range: 'Enter a number from {from} to {to}.', token: 'A token works for', wait: 'Proposals wait for', expires: 'Access ends on', expiresHelp: 'Optional. From the start of this day (UTC) nothing works any more.',
    text: 'Edit as text', textHelp: 'YAML. What isn’t allowed here is denied.', own: 'These rules were written as text, so the form can’t show them.', form: 'Back to the form', noForm: 'The form can’t show these rules. Edit them as text.', policy: 'Rules', cancel: 'Cancel', save: 'Save agent', saved: 'Agent saved',
  });
  let { agent, onclose, oncreated }: { agent: Agent | undefined; onclose: () => void; oncreated: (id: number, name: string) => void } = $props();
  // svelte-ignore state_referenced_locally
  const known = agent ? readPolicy(agent.policy) : newPolicy();
  // svelte-ignore state_referenced_locally
  let name = $state(agent?.name ?? '');
  let policy = $state<Policy>(known ?? newPolicy());
  let everySite = $state(known !== undefined && known.sites === undefined);
  let chosen = $state<string[]>(known?.sites ?? []);
  // svelte-ignore state_referenced_locally
  let text = $state(known ? undefined : agent?.policy);
  const fromForm = () => writePolicy({ ...$state.snapshot(policy), sites: everySite ? undefined : $state.snapshot(chosen) });

  function backToForm() {
    const read = readPolicy(text ?? '');
    if (!read) return void toast(t('noForm'), { type: 'warning' });
    policy = read;
    everySite = read.sites === undefined;
    chosen = read.sites ?? [];
    text = undefined;
  }
  const outside = (key: keyof typeof LIMITS) => {
    const [from, to] = LIMITS[key];
    const value = policy[key];
    return !(Number.isInteger(value) && value >= from && value <= to) && t('range', { from, to });
  };
  const form = new Form(async () => {
    const problems = text === undefined ? { sites: !everySite && !chosen.length && t('noSites'), callsPerMinute: outside('callsPerMinute'), callsPerDay: outside('callsPerDay'), changesPerHour: outside('changesPerHour') } : {};
    if (!form.check({ name: !name.trim() && t('noName'), ...problems })) return;
    const body = { name: name.trim(), policy: text ?? fromForm() };
    const created = agent ? undefined : await ok(api.POST('/agents', { body }));
    if (agent) await ok(api.PUT('/agents/{id}', { params: { path: { id: agent.id } }, body }));
    await queryClient.invalidateQueries({ queryKey: keys.agents.all });
    toast(t('saved'), { type: 'success' });
    onclose();
    if (created) oncreated(created.id, body.name);
  }, ['name', 'policy']);
  const TOKENS = [15, 60, 480, 1440, 10_080, 43_200];
  const WAITS = [15, 60, 240, 720, 1440];
  const times = (list: number[], own: number) => [...new Set([...list, own])].sort((a, b) => a - b).map((value) => ({ value, label: period(value * 60) }));
  const asking = [{ value: 'off' as const, label: t('off') }, { value: 'ask' as const, label: t('ask') }];
</script>

<Dialog title={agent ? t('edit', { name: agent.name }) : t('add')} size="lg" {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-5">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <TextField label={t('name')} bind:value={name} maxlength={60} autocomplete="off" class="max-w-sm" required error={form.field('name')} />
    {#if text !== undefined}
      {#if agent && !known}<Notice>{t('own')}</Notice>{/if}
      <TextArea label={t('policy')} help={t('textHelp')} mono rows={14} spellcheck={false} bind:value={text} error={form.field('policy')} />
      <div><button type="button" class="btn btn-sm" onclick={backToForm}>{t('form')}</button></div>
    {:else}
      <fieldset class="grid gap-2">
        <legend class="label">{t('scope')}</legend>
        <div class="flex flex-wrap gap-x-6 text-[13px]">
          {#each [[false, t('some')], [true, t('all')]] as const as [value, label] (label)}
            <label class="flex min-h-7 items-center gap-2"><input type="radio" class="checkbox" name="scope" {value} bind:group={everySite} />{label}</label>
          {/each}
        </div>
        {#if !everySite}<SitePicker label={t('pick')} idOf={(site) => site.name} bind:chosen error={form.field('sites')} />{/if}
      </fieldset>
      <fieldset class="grid gap-3">
        <legend class="text-[13px] font-semibold">{t('rights')}</legend>
        <p class="text-xs text-muted">{t('looks')}</p>
        <div class="grid gap-4 sm:grid-cols-3">
          <Select label={t('everyday')} help={t('everydayHelp')} bind:value={policy.reversible} options={[...asking, { value: 'run' as const, label: t('run') }]} />
          <Select label={t('change')} help={t('changeHelp')} bind:value={policy.change} options={asking} />
          <Select label={t('destructive')} help={t('destructiveHelp')} bind:value={policy.destructive} options={asking} />
        </div>
        <Checkbox label={t('files')} help={t('filesHelp')} bind:checked={policy.files} />
      </fieldset>
      <fieldset>
        <legend class="mb-2 text-[13px] font-semibold">{t('limits')}</legend>
        <div class="grid items-start gap-4 sm:grid-cols-3">
          {#each [['callsPerMinute', t('minute')], ['callsPerDay', t('day')], ['changesPerHour', t('hour')]] as const as [key, label] (key)}
            <TextField {label} inputmode="numeric" maxlength={6} autocomplete="off" bind:value={() => (Number.isNaN(policy[key]) ? '' : String(policy[key])), (value) => (policy[key] = /^\d+$/.test(value.trim()) ? Number(value) : NaN)} error={form.field(key)} />
          {/each}
          <Select label={t('token')} bind:value={policy.tokenMinutes} options={times(TOKENS, policy.tokenMinutes)} />
          <Select label={t('wait')} bind:value={policy.approvalMinutes} options={times(WAITS, policy.approvalMinutes)} />
          <TextField label={t('expires')} type="date" help={t('expiresHelp')} bind:value={policy.expires} />
        </div>
      </fieldset>
      {#if form.field('policy')}<Notice type="error">{form.field('policy')}</Notice>{/if}
      <div><button type="button" class="btn btn-ghost btn-sm" onclick={() => (text = fromForm())}>{t('text')}</button></div>
    {/if}
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('save')} busy={form.busy} />
  {/snippet}
</Dialog>
