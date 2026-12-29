<script lang="ts">
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { fileSource } from './source.ts';
  import type { Entry } from './paths.ts';
  import { flip, has, isOctal, octal, presetOf, presets, RIGHTS, tooOpen, type Preset } from './permissions.ts';

  const t = messages('sites.permissions', {
    title: 'Access to “{name}”', who: 'Who may use it?', normal: 'Normal', private: 'Private', readonly: 'Read only', executable: 'Executable', custom: 'Custom',
    normalFile: 'The site can change it, the web server can deliver it to visitors.', privateFile: 'Only the site itself can read it. Good for files with passwords.', readonlyFile: 'Nobody can change it, not even the site, until you change this again.', executableFile: 'Like Normal, and it can be started as a program.',
    normalDir: 'The site can change its content, the web server can deliver it to visitors.', privateDir: 'Only the site itself can look inside. Visitors get nothing from it.', customText: 'Choose exactly who may do what.',
    site: 'The site', group: 'Its group', others: 'Everyone else, such as the web server', read: 'Read', change: 'Change', run: 'Run', enter: 'Open', code: 'As a number', codeHelp: 'Three digits from 0 to 7, as used by chmod.', bad: 'Enter three digits from 0 to 7, such as 644.',
    open: 'Everyone else may change it. Other programs on this server could then plant content in your site.', only: 'This changes only the folder itself, not what is inside.', save: 'Change access', cancel: 'Cancel',
  });
  const projects = messages('sites.permissionsProjects', {
    normalFile: 'The workspace can change it, other users of this server can read it.', privateFile: 'Only the workspace itself can read it. Good for files with passwords.', readonlyFile: 'Nobody can change it, not even the workspace, until you change this again.', executableFile: 'Like Normal, and it can be started as a program.',
    normalDir: 'The workspace can change its content, other users of this server can read it.', privateDir: 'Only the workspace itself can look inside.',
    site: 'The workspace', open: 'Everyone else may change it. Other programs on this server could then plant content in your projects.',
  });
  let { entry, path, onclose, ondone }: { entry: Entry; path: string; onclose: () => void; ondone: () => void } = $props();
  const source = fileSource();
  // svelte-ignore state_referenced_locally
  let mode = $state(octal(entry.mode));
  // svelte-ignore state_referenced_locally
  let choice = $state<Preset | 'custom'>(presetOf(entry.mode, entry.dir) ?? 'custom');
  const valid = $derived(isOctal(mode));

  const own = (key: 'normalFile' | 'site' | 'open') => (source.kind === 'site' ? t(key) : projects(key));

  function choose(next: Preset | 'custom') {
    choice = next;
    mode = presets(entry.dir).find(([preset]) => preset === next)?.[1] ?? mode;
  }
  const text = (preset: Preset) => own(`${preset}${entry.dir ? 'Dir' : 'File'}` as 'normalFile');
  const right = (value: (typeof RIGHTS)[number]) => t(value === 4 ? 'read' : value === 2 ? 'change' : entry.dir ? 'enter' : 'run');
  const WHO = ['site', 'group', 'others'] as const;
  const whoName = (who: 0 | 1 | 2) => (who === 0 ? own('site') : t(WHO[who]));

  const form = new Form(async () => {
    if (!form.check({ mode: !valid && t('bad') })) return;
    await source.chmod({ path, mode });
    ondone(); // needs what the dialog was opened with
    onclose();
  }, ['mode']);
</script>

<Dialog title={t('title', { name: entry.name })} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-3">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <div class="grid gap-2" role="radiogroup" aria-label={t('who')}>
      {#each [...presets(entry.dir).map(([preset]) => preset), 'custom' as const] as preset (preset)}
        <label class="choice">
          <input type="radio" class="checkbox mt-0.5" name="access" value={preset} checked={choice === preset} onchange={() => choose(preset)} aria-describedby="access-{preset}" />
          <span class="min-w-0 flex-1"><span class="block text-[13px] font-medium">{t(preset)}</span><span id="access-{preset}" class="help mt-0 block">{preset === 'custom' ? t('customText') : text(preset)}</span></span>
          {#if preset !== 'custom'}<span class="font-mono text-xs text-subtle">{presets(entry.dir).find(([one]) => one === preset)![1]}</span>{/if}
        </label>
      {/each}
    </div>
    {#if choice === 'custom'}
      <div class="overflow-clip rounded-md border border-border"><table class="table-grid">
        <thead><tr><td class="bg-surface-2"></td>{#each RIGHTS as value (value)}<th scope="col">{right(value)}</th>{/each}</tr></thead>
        <tbody>
          {#each [0, 1, 2] as const as who (who)}
            <tr>
              <th scope="row" class="static bg-transparent font-normal whitespace-normal">{whoName(who)}</th>
              {#each RIGHTS as value (value)}<td><input type="checkbox" class="checkbox size-6" aria-label="{whoName(who)}: {right(value)}" checked={valid && has(mode, who, value)} disabled={!valid} onchange={() => (mode = flip(mode, who, value))} /></td>{/each}
            </tr>
          {/each}
        </tbody>
      </table></div>
      <TextField label={t('code')} help={t('codeHelp')} bind:value={mode} mono maxlength={3} inputmode="numeric" autocomplete="off" class="max-w-48" error={form.field('mode')} />
    {/if}
    {#if valid && tooOpen(mode)}<Notice type="warning">{own('open')}</Notice>{/if}
    {#if entry.dir}<p class="text-xs text-muted">{t('only')}</p>{/if}
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('save')} busy={form.busy} />
  {/snippet}
</Dialog>
