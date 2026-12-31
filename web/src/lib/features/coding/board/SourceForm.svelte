<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import PasswordField from '#lib/ui/PasswordField.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { repositoriesOptions, type Workspace } from '../queries.ts';
  import { refreshBoard } from './actions.ts';
  import { foldersOf, isTrelloKey, isTrelloToken, repositoryOf, type Card, type Server } from './board.ts';
  import FolderField from './FolderField.svelte';
  import TrelloFields from './TrelloFields.svelte';

  const t = messages('coding.board.connect', {
    titleAny: 'Connect GitHub, GitLab or Trello', text: 'The panel reads its open issues when you ask for them. It never looks by itself and changes nothing there. A connection also gives you the link for a pull request.',
    textTrello: 'The panel reads the cards of one board when you ask for them. It never looks by itself and changes nothing there.', trello: 'Trello', board: 'Address of the board', boardHelp: 'Such as https://trello.com/b/AbCd1234/shop. The short part AbCd1234 is enough.', noBoard: 'Enter the address of the board, such as https://trello.com/b/AbCd1234/shop.',
    noApiKey: 'Enter the API key as Trello shows it, without spaces.', noToken: 'Enter the token as Trello shows it, without spaces.',
    server: 'Where it is', github: 'GitHub', gitlab: 'GitLab', ownGithub: 'GitHub on a server of your own', ownGitlab: 'GitLab on a server of your own', host: 'Name of the server', hostHelp: 'Such as gitlab.example.com. It has to be reachable from the internet by HTTPS.', noHost: 'Enter the name of the server.',
    project: 'Repository', projectHelp: 'Such as shop/website. You can also paste its address.', noProject: 'Enter the repository.',
    key: 'Key', keyHelp: 'Leave it empty for a public repository. It is stored encrypted and never shown again.', how: 'Which key a private repository needs',
    githubKey: 'A fine-grained token for this repository alone, with the permission “Issues: read” and no other.', gitlabKey: 'An access token of the project, not of your account, with the scope read_api and no other. It is in the project under Settings, Access tokens.', make: 'Create it on GitHub', newTab: '(opens in a new tab)',
    submit: 'Connect', cancel: 'Cancel',
  });
  const HOSTS = { github: 'github.com', gitlab: 'gitlab.com', trello: 'trello.com', 'own-github': '', 'own-gitlab': '' };
  let { workspace, cards, onsaved, onclose }: { workspace: Workspace; cards: Card[]; onsaved: () => unknown; onclose: () => void } = $props();
  const projects = createQuery(() => repositoriesOptions(workspace.id));
  let server = $state<Server>('github');
  let host = $state('');
  let project = $state('');
  let key = $state('');
  let trelloKey = $state('');
  let token = $state('');
  let chosen = $state<string>();
  const folder = $derived(chosen ?? projects.data?.[0] ?? '.');
  const folders = $derived(foldersOf(projects.data ?? [], workspace.consoles.map((console) => console.folder), cards.map((card) => card.folder)));
  const github = $derived(server === 'github' || server === 'own-github');
  const trello = $derived(server === 'trello');

  /** A whole address fills in the server as well: once it is pasted or typed to the end, not letter by letter. */
  function takeApart() {
    const found = repositoryOf(project);
    if (found.server && (found.server === 'trello' || found.project.includes('/'))) [project, server, host] = [found.project, found.server, found.host!];
  }
  const form = new Form(async () => {
    takeApart();
    const name = HOSTS[server] || host.trim();
    const board = project.trim();
    const [apiKey, secret] = [trelloKey.trim(), token.trim()];
    if (!form.check(trello
      ? { project: !/^[A-Za-z0-9]{8}$/.test(board) && t('noBoard'), key: !isTrelloKey(apiKey) && t('noApiKey'), token: !isTrelloToken(secret) && t('noToken') }
      : { host: !name && t('noHost'), project: !board && t('noProject') })) return;
    const access = trello ? `${apiKey}:${secret}` : key.trim();
    await ok(api.POST('/coding/workspaces/{id}/sources', { params: { path: { id: workspace.id } }, body: { kind: trello ? 'trello' : github ? 'github' : 'gitlab', host: name, project: board, folder: folder.trim(), ...(access && { key: access }) } }));
    await refreshBoard();
    onsaved();
  }, ['host', 'project', 'folder', 'key', 'token']);
</script>

<Dialog title={t('titleAny')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <p class="text-[13px] text-muted">{t(trello ? 'textTrello' : 'text')}</p>
    <Select label={t('server')} bind:value={server} options={[{ value: 'github', label: t('github') }, { value: 'gitlab', label: t('gitlab') }, { value: 'trello', label: t('trello') }, { value: 'own-gitlab', label: t('ownGitlab') }, { value: 'own-github', label: t('ownGithub') }]} />
    {#if !HOSTS[server]}<TextField label={t('host')} help={t('hostHelp')} bind:value={host} mono maxlength={253} autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('host')} />{/if}
    <TextField label={t(trello ? 'board' : 'project')} help={t(trello ? 'boardHelp' : 'projectHelp')} bind:value={project} onblur={takeApart} onpaste={() => setTimeout(takeApart)} mono maxlength={300} autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('project')} />
    <FolderField bind:value={() => folder, (value) => (chosen = value)} {folders} error={form.field('folder')} />
    {#if trello}<TrelloFields bind:key={trelloKey} bind:token keyError={form.field('key')} tokenError={form.field('token')} />
    {:else}
      <PasswordField label={t('key')} name="repository-key" help={t('keyHelp')} bind:value={key} autocomplete="off" required={false} error={form.field('key')} />
      <Notice type="info">
        <p class="font-medium">{t('how')}</p>
        <p>{t(github ? 'githubKey' : 'gitlabKey')} {#if server === 'github'}<a class="link" href="https://github.com/settings/personal-access-tokens/new" target="_blank" rel="noopener noreferrer">{t('make')} <span class="sr-only">{t('newTab')}</span></a>{/if}</p>
      </Notice>
    {/if}
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('submit')} busy={form.busy} />
  {/snippet}
</Dialog>
