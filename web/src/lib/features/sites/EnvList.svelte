<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Field from '#lib/ui/Field.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { run } from './actions.ts';
  import { isEnvName, parseEnv } from './envLines.ts';
  import { hasProcess, openSite } from './site.ts';

  const t = messages('sites.env', {
    label: 'Variables', filter: 'Filter variables', name: 'Name', value: 'Value', hidden: 'stored, not shown', actions: 'Actions', add: 'Add variable', addTitle: 'Add a variable', change: 'Change value', changeOf: 'Change value of {name}', changeTitle: 'New value for {name}', remove: 'Delete {name}',
    intro: 'Settings and passwords your app reads when it starts, such as DATABASE_URL. Values are stored encrypted and never shown again. A change restarts the site.', none: 'No variables yet', noneText: 'Keep passwords here instead of in your files.', static: 'This site has no running process, so only build steps and scheduled commands see these variables.',
    nameHelp: 'Letters, digits and _, e.g. MAILER_DSN', valueHelp: 'One line. It cannot be read here again after saving.', badName: 'Use letters, digits and _, and do not start with a digit.', taken: 'This variable exists already. Saving replaces its value.', replace: 'Replace value', line: 'Line breaks are not possible.', save: 'Save', cancel: 'Cancel',
    removeTitle: 'Delete {name}?', removeBody: 'The site restarts without this variable. Its value cannot be restored.', removeAction: 'Delete variable',
    addMany: 'Add several', addManyTitle: 'Add several variables', lines: 'Variables', linesHelp: 'One per line as NAME=value, as in a .env file. Existing names get the new value. The site restarts once.', badLine: 'Line {line} is not NAME=value with a name of letters, digits and _.', twice: '{name} is entered twice.', empty: 'Enter at least one line NAME=value.', tooMany: 'Enter at most 200 variables.', replaced: 'These get a new value: {names}', saveAll: 'Save all',
  });
  type Variable = { name: string };
  const open = openSite();
  const site = $derived(open());
  const { id } = open();
  const params = { path: { site_id: id } };
  const key = keys.sites.sub(id, 'env');
  const query = createQuery(() => ({ queryKey: key, queryFn: () => ok(api.GET('/sites/{site_id}/env', { params })) }));
  /** '' adds a variable, a name changes its value. */
  let editing = $state<string>();
  let name = $state('');
  let value = $state('');
  const taken = $derived(!editing && (query.data ?? []).some((one) => one.name === name.trim()));

  let many = $state(false);
  let text = $state('');
  const replaced = $derived(parseEnv(text).variables.filter((one) => (query.data ?? []).some(({ name }) => name === one.name)).map((one) => one.name));
  const batch = new Form(async () => {
    const { variables, bad, twice } = parseEnv(text);
    const problem = (bad && t('badLine', { line: bad })) || (twice && t('twice', { name: twice })) || (!variables.length && t('empty')) || (variables.length > 200 && t('tooMany'));
    if (!batch.check({ variables: problem })) return;
    await startJob(ok(api.PUT('/sites/{site_id}/env/batch', { params, body: { variables } })));
    closeMany();
    await queryClient.invalidateQueries({ queryKey: key });
  }, ['variables']);
  function addMany() {
    batch.check({});
    batch.message = undefined;
    many = true;
  }
  function closeMany() {
    many = false;
    text = '';
  }
  function edit(which: string) {
    editing = name = which;
    value = '';
  }
  const form = new Form(async () => {
    const clean = name.trim();
    if (!form.check({ name: !isEnvName(clean) && t('badName'), value: /[\r\n]/.test(value) && t('line') })) return;
    await startJob(ok(api.PUT('/sites/{site_id}/env', { params, body: { name: clean, value } })));
    editing = undefined;
    value = '';
    await queryClient.invalidateQueries({ queryKey: key });
  }, ['name', 'value']);
  async function remove(which: string) {
    if (!(await confirmAction({ title: t('removeTitle', { name: which }), body: t('removeBody'), action: t('removeAction'), danger: true }))) return;
    if (await run(ok(api.DELETE('/sites/{site_id}/env', { params: { ...params, query: { name: which } } })))) await queryClient.invalidateQueries({ queryKey: key });
  }
  const columns: Column<Variable>[] = [
    { key: 'name', label: t('name'), value: (one) => one.name, cell: nameCell },
    { key: 'value', label: t('value'), quiet: true, cell: valueCell, from: 'sm' },
    { key: 'actions', label: t('actions'), quiet: true, cell: actionCell, num: true },
  ];
</script>

{#snippet nameCell(one: Variable)}<span class="font-mono text-[13px] font-medium break-all">{one.name}</span>{/snippet}
{#snippet valueCell()}<span class="text-xs text-subtle">{t('hidden')}</span>{/snippet}
{#snippet actionCell(one: Variable)}
  <span class="flex justify-end gap-1">
    <button type="button" class="btn btn-ghost btn-sm" aria-label={t('changeOf', { name: one.name })} onclick={() => edit(one.name)}>{t('change')}</button>
    <button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('remove', { name: one.name })} title={t('remove', { name: one.name })} onclick={() => remove(one.name)}><Icon name="trash" /></button>
  </span>
{/snippet}

<p class="max-w-3xl text-[13px] text-muted">{t('intro')}</p>
{#if !hasProcess(site.config.kind)}<Notice>{t('static')}</Notice>{/if}
<Load {query} rows={4}>
  {#snippet children(list)}
    <Table label={t('label')} rows={list} {columns} key={(one) => one.name} filter={list.length > 8 ? t('filter') : undefined}>
      {#snippet toolbar()}
        <button type="button" class="btn btn-sm" onclick={addMany}><Icon name="list-checks" />{t('addMany')}</button>
        <button type="button" class="btn btn-sm btn-primary" onclick={() => edit('')}><Icon name="plus" />{t('add')}</button>
      {/snippet}
      {#snippet empty()}<EmptyState icon="list-checks" title={t('none')} text={t('noneText')} />{/snippet}
    </Table>
  {/snippet}
</Load>

{#if editing !== undefined}
  <Dialog title={editing ? t('changeTitle', { name: editing }) : t('addTitle')} onclose={() => (editing = undefined)} onsubmit={form.submit} busy={form.busy}>
    <div class="grid gap-4">
      {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
      {#if !editing}<TextField label={t('name')} help={t('nameHelp')} bind:value={name} mono maxlength={128} autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('name')} />{/if}
      <Field label={t('value')} help={t('valueHelp')} error={form.field('value')}>
        {#snippet children(control)}<textarea class="textarea min-h-0 font-mono text-[13px]" rows="3" maxlength="32768" autocomplete="off" autocapitalize="off" spellcheck="false" {...control} bind:value></textarea>{/snippet}
      </Field>
      {#if taken}<Notice type="warning">{t('taken')}</Notice>{/if}
    </div>
    {#snippet footer()}
      <button type="button" class="btn" onclick={() => (editing = undefined)}>{t('cancel')}</button>
      <SubmitButton label={taken ? t('replace') : t('save')} busy={form.busy} />
    {/snippet}
  </Dialog>
{/if}

{#if many}
  <Dialog title={t('addManyTitle')} size="lg" onclose={closeMany} onsubmit={batch.submit} busy={batch.busy}>
    <div class="grid gap-4">
      {#if batch.message}<Notice type="error">{batch.message}</Notice>{/if}
      <Field label={t('lines')} help={t('linesHelp')} error={batch.field('variables')}>
        {#snippet children(control)}<textarea class="textarea font-mono text-[13px]" rows="10" autocomplete="off" autocapitalize="off" spellcheck="false" {...control} bind:value={text}></textarea>{/snippet}
      </Field>
      {#if replaced.length}<Notice type="warning">{t('replaced', { names: replaced.join(', ') })}</Notice>{/if}
    </div>
    {#snippet footer()}
      <button type="button" class="btn" onclick={closeMany}>{t('cancel')}</button>
      <SubmitButton label={t('saveAll')} busy={batch.busy} />
    {/snippet}
  </Dialog>
{/if}
