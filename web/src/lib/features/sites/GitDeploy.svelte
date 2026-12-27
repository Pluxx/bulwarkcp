<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { jobsOptions } from '#lib/features/jobs/queries.ts';
  import { dateTime } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { jobsPanel } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import CopyButton from '#lib/ui/CopyButton.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SecretOnce from '#lib/ui/SecretOnce.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { run } from './actions.ts';
  import { failedDeploy, releaseTime, stepLabel } from './builds.ts';
  import GitPreviews from './GitPreviews.svelte';
  import GitDialog from './GitDialog.svelte';
  import { openSite } from './site.ts';

  const t = messages('sites.deploy', {
    none: 'Deploy from a Git repository', noneText: 'Each deploy fetches your branch into a new folder, runs the build steps and only then switches the site over. If something fails, the old version stays online.', setUp: 'Set up Git deploy', proxy: 'Not available for a proxy', proxyText: 'A proxy only passes requests on and has no files of its own.',
    deploy: 'Deploy now', edit: 'Edit', source: 'Source', branch: 'Branch or tag', repository: 'Repository', steps: 'Build steps', noSteps: 'None', shared: 'Kept between deploys', nothingShared: 'Nothing', keep: 'Old versions kept', check: 'Checked after a deploy', noCheck: 'Off', last: 'Last deploy', never: 'Not deployed yet', at: 'commit {commit}',
    first: 'After the first deploy, the site is served from current/{folder}: “current” always points to the newest version. Files that are in the public folder now stay on the server but are no longer shown. Uploads and other files that have to survive a deploy belong under “Kept between deploys”.', firstApp: 'After the first deploy, the app runs in current/, which always points to the newest version. Files that have to survive a deploy belong under “Kept between deploys”.',
    key: 'Deploy key', keyText: 'For private repositories: add this key at your Git host as a deploy key. Reading is enough.', keyWhere: 'GitHub: Settings, Deploy keys. GitLab: Settings, Repository, Deploy keys.', copyKey: 'Copy key',
    hook: 'Deploy on every push', hookText: 'Your Git host tells this server about new commits through a webhook', url: 'Webhook URL', copyUrl: 'Copy the webhook URL', newSecret: 'Create a secret', secret: 'Webhook secret', secretText: 'The secret proves that a call really comes from your Git host. Add a webhook for push events there with this URL and the secret. It is shown only once.', hookGithub: 'GitHub, Gitea, Forgejo: field “Secret”, content type application/json.', hookGitlab: 'GitLab: field “Secret token”.', hookBitbucket: 'Bitbucket Cloud: field “Secret”.', secretTitle: 'Create a new webhook secret?', secretBody: 'If a webhook is already set up, its old secret stops working until you enter the new one there.',
    releases: 'Versions', noReleases: 'No versions yet', noReleasesText: 'Each deploy adds one. You can go back to an earlier one at any time.', current: 'online now', rollback: 'Go back to this version', rollbackOf: 'Go back to this version: {date}', rollbackTitle: 'Go back to the version of {date}?', rollbackBody: 'The site switches to the files of this version at once. The database is not changed: if a newer version altered it, the old files may not fit.', rollbackAction: 'Go back',
    remove: 'Remove Git deploy', removeTitle: 'Remove Git deploy?', removeBody: 'No more deploys, also not by webhook. The files and the version that is online stay, and the site keeps running from them. The repository settings, the webhook secret and the deploy key are deleted. Also remove the webhook and the key at your Git host.', removed: 'Git deploy removed',
    failed: 'The last deploy failed: {error}', stays: 'The version before it stays online.', log: 'Show log',
  });
  const open = openSite();
  const site = $derived(open());
  const { id } = open();
  const params = { path: { site_id: id } };
  const query = createQuery(() => ({ queryKey: keys.sites.sub(id, 'git'), queryFn: () => ok(api.GET('/sites/{site_id}/git', { params })), enabled: site.config.kind !== 'proxy' }));
  const jobs = createQuery(() => jobsOptions(id));
  const failed = $derived(failedDeploy(jobs.data));
  let editing = $state(false);
  let secret = $state('');
  let busy = $state(false);

  async function newSecret() {
    if (query.data?.webhook_secret_set && !(await confirmAction({ title: t('secretTitle'), body: t('secretBody'), action: t('newSecret') }))) return;
    busy = true;
    await attempt(async () => {
      ({ secret } = await ok(api.POST('/sites/{site_id}/git/secret', { params })));
      await queryClient.invalidateQueries({ queryKey: keys.sites.sub(id, 'git') });
    });
    busy = false;
  }
  async function rollBack(release: string) {
    if (!(await confirmAction({ title: t('rollbackTitle', { date: dateTime(releaseTime(release)) }), body: t('rollbackBody'), action: t('rollbackAction'), danger: true }))) return;
    await run(ok(api.POST('/sites/{site_id}/git/rollback', { params, body: { release } })));
  }
  async function removeDeploy() {
    if (!(await confirmAction({ title: t('removeTitle'), body: t('removeBody'), action: t('remove'), danger: true }))) return;
    await attempt(async () => {
      await ok(api.DELETE('/sites/{site_id}/git', { params }));
      secret = '';
      toast(t('removed'), { type: 'success' });
      await queryClient.invalidateQueries({ queryKey: keys.sites.sub(id, 'git') });
    });
  }
  const docroot = $derived(site.config.docroot.replace(/^current\/?/, '').replace(/^\.$/, ''));
</script>

{#snippet source(git: Schemas['GitDeploy'])}
  <Section title={t('source')}>
    {#snippet actions()}
      {#if allowed('deleteGitDeploy')}<button type="button" class="btn btn-sm" onclick={removeDeploy}><Icon name="trash" />{t('remove')}</button>{/if}
      <button type="button" class="btn btn-sm" onclick={() => (editing = true)}><Icon name="pencil" />{t('edit')}</button>
      <button type="button" class="btn btn-sm btn-primary" onclick={() => run(ok(api.POST('/sites/{site_id}/git/deploy', { params })), { log: true })}><Icon name="git-branch" />{t('deploy')}</button>
    {/snippet}
    <dl class="grid gap-x-8 gap-y-3 px-4 py-3 text-[13px] sm:grid-cols-2">
      <div class="min-w-0"><dt class="text-xs text-muted">{t('repository')}</dt><dd class="font-mono break-all">{git.repository}</dd></div>
      <div class="min-w-0"><dt class="text-xs text-muted">{t('branch')}</dt><dd class="font-mono break-all">{git.ref}</dd></div>
      <div class="min-w-0"><dt class="text-xs text-muted">{t('steps')}</dt><dd>{#if git.build.length}<ol>{#each git.build as step (step)}<li>{stepLabel(step)}</li>{/each}</ol>{:else}{t('noSteps')}{/if}</dd></div>
      <div class="min-w-0"><dt class="text-xs text-muted">{t('shared')}</dt><dd class="font-mono break-all">{#if git.shared.length}{git.shared.join(', ')}{:else}<span class="font-sans">{t('nothingShared')}</span>{/if}</dd></div>
      <div class="min-w-0"><dt class="text-xs text-muted">{t('last')}</dt><dd>{#if git.last_deploy_at}<Time at={git.last_deploy_at} />{#if git.last_commit}<span class="block font-mono text-xs break-all text-muted">{t('at', { commit: git.last_commit })}</span>{/if}{:else}{t('never')}{/if}</dd></div>
      <div class="min-w-0"><dt class="text-xs text-muted">{t('keep')}</dt><dd>{git.keep}</dd></div>
      <div class="min-w-0"><dt class="text-xs text-muted">{t('check')}</dt><dd class="break-all">{#if git.check_path}<span class="font-mono">{git.check_path}</span>{:else}{t('noCheck')}{/if}</dd></div>
    </dl>
  </Section>
{/snippet}
{#snippet versions(git: Schemas['GitDeploy'])}
  <Section title={t('releases')}>
    {#if git.releases.length === 0}<EmptyState icon="layers" title={t('noReleases')} text={t('noReleasesText')} />{/if}
    <ul class="divide-y divide-border">
      {#each git.releases.toSorted().reverse() as release (release)}
        <li class="flex min-h-11 flex-wrap items-center gap-x-3 gap-y-1 px-4 py-1.5 text-[13px]">
          <span class="min-w-0 flex-1"><Time at={releaseTime(release)} exact /> <span class="font-mono text-xs text-subtle max-sm:hidden">{release}</span></span>
          {#if release === git.current}<span class="inline-flex items-center gap-1 font-medium"><Icon name="check" class="text-success" />{t('current')}</span>
          {:else}<button type="button" class="btn btn-sm" aria-label={t('rollbackOf', { date: dateTime(releaseTime(release)) })} onclick={() => rollBack(release)}><Icon name="rotate-ccw" />{t('rollback')}</button>{/if}
        </li>
      {/each}
    </ul>
  </Section>
{/snippet}

{#if site.config.kind === 'proxy'}
  <div class="card"><EmptyState icon="git-branch" title={t('proxy')} text={t('proxyText')} /></div>
{:else}
  <Load {query} rows={6}>
    {#snippet children(git)}
      {#if !git.repository}
        <div class="card"><EmptyState icon="git-branch" title={t('none')} text={t('noneText')}><button type="button" class="btn btn-primary" onclick={() => (editing = true)}>{t('setUp')}</button></EmptyState></div>
      {:else}
        <div class="grid gap-4">
          {#if !git.releases.length}<Notice>{site.config.kind === 'app' ? t('firstApp') : t('first', { folder: docroot })}</Notice>{/if}
          {#if failed}<Notice type="error">{t('failed', { error: failed.error })} {#if git.releases.length}{t('stays')}{/if} <button type="button" class="link" onclick={() => jobsPanel.show(failed.id)}>{t('log')}</button></Notice>{/if}
          {@render source(git)}
          {#if allowed('listPreviews') && (git.previews?.domain || allowed('createPreview'))}<GitPreviews {id} {git} />{/if}
          <div class="grid items-start gap-4 lg:grid-cols-2">
            {@render versions(git)}
            <div class="grid gap-4">
              {#if git.deploy_key}
                <Section title={t('key')} text={t('keyText')}>
                  <div class="grid gap-2 p-4"><p class="rounded-md border border-border bg-surface-2 p-2 font-mono text-xs break-all select-all">{git.deploy_key}</p><div class="flex flex-wrap items-center justify-between gap-2"><p class="text-xs text-muted">{t('keyWhere')}</p><CopyButton value={git.deploy_key} label={t('copyKey')} text /></div></div>
                </Section>
              {/if}
              <Section title={t('hook')} text={t('hookText')}>
                <div class="grid gap-3 p-4">
                  <div><p class="text-xs text-muted">{t('url')}</p><p class="flex items-center gap-1 font-mono text-xs"><span class="min-w-0 break-all">{git.webhook_url}</span><CopyButton value={git.webhook_url} label={t('copyUrl')} /></p></div>
                  {#if secret}<SecretOnce label={t('secret')} value={secret} />{/if}
                  <p class="text-xs text-muted">{t('secretText')}</p>
                  <ul class="text-xs text-muted"><li>{t('hookGithub')}</li><li>{t('hookGitlab')}</li><li>{t('hookBitbucket')}</li></ul>
                  <button type="button" class="btn btn-sm justify-self-start" disabled={busy} onclick={newSecret}><Icon name="key" />{t('newSecret')}</button>
                </div>
              </Section>
            </div>
          </div>
        </div>
      {/if}
      {#if editing}<GitDialog {git} onclose={() => (editing = false)} />{/if}
    {/snippet}
  </Load>
{/if}
