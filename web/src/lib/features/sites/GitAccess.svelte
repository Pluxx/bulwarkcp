<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import CopyButton from '#lib/ui/CopyButton.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import SecretOnce from '#lib/ui/SecretOnce.svelte';
  import Section from '#lib/ui/Section.svelte';
  import DeployKey from './DeployKey.svelte';

  const t = messages('sites.gitAccess', {
    hook: 'Deploy on every push', hookText: 'Your Git host tells this server about new commits through a webhook', url: 'Webhook URL', copyUrl: 'Copy the webhook URL', newSecret: 'Create a secret', secret: 'Webhook secret', secretText: 'The secret proves that a call really comes from your Git host. Add a webhook for push events there with this URL and the secret. It is shown only once.', hookGithub: 'GitHub, Gitea, Forgejo: field “Secret”, content type application/json.', hookGitlab: 'GitLab: field “Secret token”.', hookBitbucket: 'Bitbucket Cloud: field “Secret”.', secretTitle: 'Create a new webhook secret?', secretBody: 'If a webhook is already set up, its old secret stops working until you enter the new one there.',
  });
  /** What the Git host has to know: the key for a private repository and the webhook. */
  let { siteId: id, git }: { siteId: number; git: Schemas['GitDeploy'] } = $props();
  const params = $derived({ path: { site_id: id } });
  let secret = $state('');
  let busy = $state(false);

  async function newSecret() {
    if (git.webhook_secret_set && !(await confirmAction({ title: t('secretTitle'), body: t('secretBody'), action: t('newSecret') }))) return;
    busy = true;
    await attempt(async () => {
      ({ secret } = await ok(api.POST('/sites/{site_id}/git/secret', { params })));
      await queryClient.invalidateQueries({ queryKey: keys.sites.sub(id, 'git') });
    });
    busy = false;
  }
</script>

<div class="grid min-w-0 gap-4">
  {#if git.deploy_key}<DeployKey value={git.deploy_key} />{/if}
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
