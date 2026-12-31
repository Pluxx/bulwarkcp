<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import PasswordField from '#lib/ui/PasswordField.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { isTrelloKey, trelloAsk } from './board.ts';

  const t = messages('coding.board.trello', {
    steps: 'What Trello needs', first: 'Open or make a Power-Up at Trello. In its tab “Trello Auth” you generate an API key.', admin: 'Power-Ups at Trello', key: 'API key', keyHelp: 'Not the secret that stands below it.',
    second: 'Trello asks whether the panel may read. After “Allow” it shows a token.', ask: 'Get the token at Trello', wait: 'The link appears here once you have entered the API key.', token: 'Token', tokenHelp: 'It is stored encrypted, together with the key, and never shown again.', newTab: '(opens in a new tab)',
    rights: 'The panel may only read, but the token covers all boards of your account. You can revoke it at any time in the settings of your Trello account.',
  });
  let { key = $bindable(), token = $bindable(), keyError, tokenError }: { key: string; token: string; keyError: string | undefined; tokenError: string | undefined } = $props();
</script>

{#snippet away(href: string, text: string)}<a class="link inline-flex min-h-6 items-center gap-1" {href} target="_blank" rel="noopener noreferrer">{text}<Icon name="external-link" class="size-3.5" /><span class="sr-only">{t('newTab')}</span></a>{/snippet}

<ol class="grid list-decimal gap-4 ps-5 text-[13px] marker:text-muted" aria-label={t('steps')}>
  <li>
    <p>{t('first')} {@render away('https://trello.com/apps/admin', t('admin'))}</p>
    <TextField class="mt-2" label={t('key')} help={t('keyHelp')} bind:value={key} mono maxlength={100} autocomplete="off" autocapitalize="off" spellcheck={false} required error={keyError} />
  </li>
  <li>
    <p>{t('second')} <span role="status">{#if isTrelloKey(key.trim())}{@render away(trelloAsk(key.trim()), t('ask'))}{:else}<span class="text-muted">{t('wait')}</span>{/if}</span></p>
    <div class="mt-2"><PasswordField label={t('token')} name="trello-token" help={t('tokenHelp')} bind:value={token} autocomplete="off" error={tokenError} /></div>
  </li>
</ol>
<p class="text-[13px] text-muted">{t('rights')}</p>
