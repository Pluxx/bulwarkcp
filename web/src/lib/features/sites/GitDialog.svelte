<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { run } from './actions.ts';
  import { isRepository, offeredSteps, stepLabel, stepsFor, toggleStep } from './builds.ts';
  import LinesField from './settings/LinesField.svelte';
  import { isPagePath, linesOf } from './settings/form.ts';
  import { openSite } from './site.ts';

  const t = messages('sites.gitDialog', {
    title: 'Git deploy', repository: 'Repository', repositoryHelp: 'E.g. git@github.com:you/shop.git, or https://… for a public one', badRepository: 'Enter an address such as git@github.com:you/shop.git.', ref: 'Branch or tag', noRef: 'Enter a branch or tag.', steps: 'Build steps', otherSteps: 'Other steps', stepsHelp: 'They run in this order after the files were fetched. If one fails, the old version stays online.',
    shared: 'Kept between deploys', sharedHelp: 'Files and folders that are not in the repository, one per line, e.g. .env or public/uploads. All versions use the same ones.', badPath: '“{name}” has to be a path inside the project.', overlap: '“{name}” lies inside another entry.', keep: 'Old versions to keep', keepHelp: 'For going back. Each one needs disk space.', badKeep: 'Enter 1 to 20.', check: 'Check the site after each deploy', checkHelp: 'Opens a page of the site. If it fails, the version from before comes back.', checkPath: 'Page to open', badCheck: 'Enter a path such as / or /status.', save: 'Save', deploy: 'Save and deploy', switch: 'The first deploy switches the site over to the files from the repository. Files that are there now stay on the server but are no longer used. Put what has to survive, such as uploads, under “Kept between deploys”.', cancel: 'Cancel', saved: 'Git deploy saved',
  });
  let { git, onclose }: { git: Schemas['GitDeploy']; onclose: () => void } = $props();
  const { id, config } = openSite()();
  // The dialog lives as long as its question.
  // svelte-ignore state_referenced_locally
  const start = git;
  let repository = $state(start.repository);
  let ref = $state(start.ref || 'main');
  let build = $state.raw(start.build);
  let shared = $state(start.shared.join('\n'));
  let keep = $state<number | null>(start.keep || 5);
  /** On for a new setup, and as it is stored for one from before. */
  let checkPath = $state((start.repository ? start.check_path : '') || '/');
  let checking = $state(!start.repository || Boolean(start.check_path));
  const steps = $derived(offeredSteps(start.available_steps, build));
  /** Chosen when the dialog opened or right for this kind of site; ticking a box moves nothing. */
  const usual = (step: string) => start.build.includes(step) || stepsFor(config.kind, step);
  const others = $derived(steps.filter((step) => !usual(step)));

  function badShared(list: string[]) {
    const wrong = list.find((path) => path.startsWith('/') || path.split('/').some((part) => part === '..' || part === '.' || !part));
    if (wrong !== undefined) return t('badPath', { name: wrong });
    const inside = list.find((path, i) => list.some((other, j) => i !== j && (path === other ? i > j : path.startsWith(`${other}/`))));
    return inside !== undefined && t('overlap', { name: inside });
  }
  /** A first setup from a public address can start at once; a private one needs the deploy key at the Git host first. */
  const ready = $derived(!start.repository && /^https:\/\//.test(repository.trim()));
  let andDeploy = false;
  const form = new Form(async () => {
    const list = linesOf(shared).map((path) => path.replace(/\/+$/, ''));
    if (!form.check({ repository: !isRepository(repository.trim()) && t('badRepository'), ref: !ref.trim() && t('noRef'), shared: badShared(list), keep: !(Number.isInteger(keep) && keep! >= 1 && keep! <= 20) && t('badKeep'), check_path: checking && !isPagePath(checkPath.trim()) && t('badCheck') })) return;
    const saved = await ok(api.PUT('/sites/{site_id}/git', { params: { path: { site_id: id } }, body: { repository: repository.trim(), ref: ref.trim(), build, shared: list, keep: keep!, check_path: checking ? checkPath.trim() : '' } }));
    queryClient.setQueryData(keys.sites.sub(id, 'git'), saved);
    if (andDeploy) await run(ok(api.POST('/sites/{site_id}/git/deploy', { params: { path: { site_id: id } } })), { log: true });
    else toast(t('saved'), { type: 'success' });
    onclose();
  }, ['repository', 'ref', 'shared', 'keep', 'check_path']);
</script>

{#snippet boxes(list: string[])}
  <ul class="grid gap-x-4 sm:grid-cols-2">
    {#each list as step (step)}
      {const place = $derived(build.indexOf(step))}
      <li><label class="flex min-h-7 items-center gap-2 text-[13px]"><input type="checkbox" class="checkbox" checked={place >= 0} onchange={() => (build = toggleStep(build, step))} /><span class="min-w-0">{stepLabel(step)}</span>{#if place >= 0 && build.length > 1}<span class="ms-auto font-mono text-xs text-subtle">{place + 1}.</span>{/if}</label></li>
    {/each}
  </ul>
{/snippet}

<Dialog title={t('title')} size="lg" {onclose} onsubmit={(event) => { andDeploy = ready; return form.submit(event); }} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    {#if ready}<Notice>{t('switch')}</Notice>{/if}
    <div class="grid gap-4 sm:grid-cols-[2fr_1fr]">
      <TextField label={t('repository')} help={t('repositoryHelp')} bind:value={repository} mono maxlength={1000} autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('repository')} />
      <TextField label={t('ref')} bind:value={ref} mono maxlength={200} autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('ref')} />
    </div>
    <fieldset aria-describedby="steps-help">
      <legend class="label">{t('steps')}</legend>
      <p id="steps-help" class="help mt-0 mb-2">{t('stepsHelp')}</p>
      {@render boxes(steps.filter(usual))}
      {#if others.length}<details class="mt-1"><summary class="min-h-6 cursor-pointer text-[13px] text-muted">{t('otherSteps')}</summary>{@render boxes(others)}</details>{/if}
    </fieldset>
    <LinesField label={t('shared')} help={t('sharedHelp')} bind:value={shared} placeholder={'.env\npublic/uploads'} error={form.field('shared')} />
    <TextField label={t('keep')} help={t('keepHelp')} type="number" min={1} max={20} step="1" bind:value={keep} class="max-w-56" error={form.field('keep')} />
    <Checkbox label={t('check')} help={t('checkHelp')} bind:checked={checking} />
    {#if checking}<TextField label={t('checkPath')} bind:value={checkPath} mono maxlength={500} autocomplete="off" autocapitalize="off" spellcheck={false} class="ms-6 max-w-sm" required error={form.field('check_path')} />{/if}
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    {#if ready}<button type="button" class="btn" disabled={form.busy} onclick={() => { andDeploy = false; void form.submit(); }}>{t('save')}</button>{/if}
    <SubmitButton label={ready ? t('deploy') : t('save')} busy={form.busy} />
  {/snippet}
</Dialog>
