<script lang="ts">
  import { maskEmails } from '#lib/mask.ts';
  import { tick } from 'svelte';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import CopyButton from '#lib/ui/CopyButton.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextArea from '#lib/ui/TextArea.svelte';
  import { MAX_SCRIPT, type Module } from './module.ts';

  const t = messages('modules.add', {
    title: 'Add a module', titleUpdate: 'Update {name}', intro: 'A module is one text file whose name ends in .star. The panel first only reads what the file says about itself. Nothing of it runs yet.', script: 'Text of the module', file: 'Choose a file', missing: 'Choose a file or paste its text.', tooLarge: 'This file is too large for a module.', next: 'Next', cancel: 'Cancel', back: 'Back',
    other: 'This file is the module “{name}”, not the one you want to update.', same: 'Exactly this file is installed already.',
    check: 'Check before you agree', version: 'Version', versions: '{from} is replaced by {to}', author: 'Author', unchecked: 'The file itself says so, nobody has checked it.', hosts: 'Servers it reaches', noHosts: 'None', apps: 'Apps it is for', added: 'New', addedText: 'This version wants more than the installed one. What is new is marked.', may: 'What it can do',
    reads: 'See the settings of the stacks of these apps, but no passwords. It can send what it sees to the servers above.', proposes: 'Propose changes to these stacks, for example software to install. Nothing is changed until somebody confirms it.', asks: 'Ask the app for information, as far as the panel allows for this app, for example who is playing.', background: 'Work on its own: where somebody switches that on, the panel asks it every minute and sends the commands it answers with to the app, without asking anybody. Only the commands that the panel allows for this are possible.', trust: 'It could propose harmful software. Only add modules from people you trust.', sha: 'Checksum (SHA-256)', shaHelp: 'You agree to exactly this file. Compare the checksum if the author publishes it.', submit: 'Agree and add', submitUpdate: 'Agree and update',
  });
  type Props = { modules: Module[]; /** The one to replace. */ update?: Module; appName: (id: string) => string; onclose: () => void; onadded: (name: string, job: number) => void };
  let { modules, update, appName, onclose, onadded }: Props = $props();
  let script = $state('');
  let checked = $state.raw<Schemas['ModuleCheck']>();
  let heading = $state<HTMLElement>();
  const installed = $derived(checked?.installed_version);

  async function show(next: typeof checked) {
    checked = next;
    form.message = undefined;
    await tick();
    heading?.focus();
  }
  const form = new Form(async () => {
    if (checked) {
      const { name, title, sha256 } = checked.header;
      return onadded(name, await startJob(ok(api.POST('/modules', { body: { script, sha256 } })), { log: 'window', title }));
    }
    if (!form.check({ script: (!script.trim() && t('missing')) || (script.length > MAX_SCRIPT && t('tooLarge')) })) return;
    const next = await ok(api.POST('/modules/check', { body: { script } }));
    const { name, title, sha256 } = next.header;
    if (!form.check({ script: (update && update.header.name !== name && t('other', { name: title })) || (modules.some(({ header }) => header.sha256 === sha256) && t('same')) })) return;
    await show(next);
  }, ['script']);

  async function read({ currentTarget: input }: Event & { currentTarget: HTMLInputElement }) {
    const file = input.files?.[0];
    input.value = '';
    if (!file) return;
    if (file.size > MAX_SCRIPT * 2) return void form.check({ script: t('tooLarge') });
    form.check({});
    script = await file.text();
  }
</script>

{#snippet names(all: string[], added: string[], mono: boolean)}
  <ul class="grid gap-0.5">
    {#each all as name (name)}<li class="flex flex-wrap items-center gap-x-2 {mono ? 'font-mono text-xs' : ''}">{mono ? name : appName(name)}{#if installed !== undefined && added.includes(name)}<span class="badge badge-warning font-sans"><Icon name="triangle-alert" />{t('added')}</span>{/if}</li>{:else}<li>{t('noHosts')}</li>{/each}
  </ul>
{/snippet}

<Dialog title={update ? t('titleUpdate', { name: update.header.title }) : t('title')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4 text-[13px]">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    {#if !checked}
      <p class="text-muted">{t('intro')}</p>
      <div class="grid justify-items-start gap-2">
        <label class="btn btn-sm focus-within:outline-2 focus-within:outline-offset-2 focus-within:outline-focus"><Icon name="upload" />{t('file')}<input type="file" class="sr-only" accept=".star,.txt" onchange={read} /></label>
        <TextArea class="w-full" label={t('script')} bind:value={script} rows={10} mono placeholder="# bulwarkcp-module: 1" autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('script')} />
      </div>
    {:else}
      {const { header, new_hosts: hosts, new_recipes: recipes, new_background: background } = $derived(checked)}
      <div class="[overflow-wrap:anywhere]">
        <h3 class="text-[15px] font-semibold outline-none" tabindex="-1" bind:this={heading}>{t('check')}</h3>
        <p class="mt-1 font-medium">{header.title}</p><p class="text-muted">{header.summary}</p>
      </div>
      {#if installed !== undefined && (hosts.length || recipes.length || background)}<Notice type="warning">{t('addedText')}</Notice>{/if}
      <dl class="grid gap-x-4 gap-y-3 [overflow-wrap:anywhere] sm:grid-cols-[9rem_minmax(0,1fr)] [&_dt]:text-muted max-sm:[&_dt]:-mb-2.5">
        <dt>{t('version')}</dt><dd>{installed && installed !== header.version ? t('versions', { from: installed, to: header.version }) : header.version}</dd>
        <dt>{t('author')}</dt><dd>{maskEmails(header.author)}<span class="block text-xs text-muted">{t('unchecked')}</span></dd>
        <dt>{t('apps')}</dt><dd>{@render names(header.recipes, recipes, false)}</dd>
        <dt>{t('hosts')}</dt><dd>{@render names(header.hosts, hosts, true)}</dd>
        <dt>{t('may')}</dt><dd><ul class="grid list-disc gap-1 ps-4"><li>{t('reads')}</li><li>{t('asks')}</li><li>{t('proposes')}</li>{#if header.background}<li>{t('background')}{#if installed !== undefined && background}{' '}<span class="badge badge-warning"><Icon name="triangle-alert" />{t('added')}</span>{/if}</li>{/if}</ul></dd>
        <dt>{t('sha')}</dt><dd><span class="flex items-start gap-1"><span class="min-w-0 flex-1 font-mono text-xs break-all select-all">{header.sha256}</span><CopyButton value={header.sha256} /></span><span class="block text-xs text-muted">{t('shaHelp')}</span></dd>
      </dl>
      <p class="flex items-start gap-2 font-medium"><Icon name="triangle-alert" class="mt-0.5 text-warning" />{t('trust')}</p>
    {/if}
  </div>
  {#snippet footer()}
    {#if checked}<button type="button" class="btn" onclick={() => show(undefined)}>{t('back')}</button>{:else}<button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>{/if}
    <SubmitButton label={!checked ? t('next') : installed === undefined ? t('submit') : t('submitUpdate')} busy={form.busy} />
  {/snippet}
</Dialog>
