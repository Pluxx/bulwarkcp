<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { page } from '$app/state';
  import { assistantPanel } from '#lib/assistant.svelte.ts';
  import ChangeById from '#lib/features/agents/ChangeById.svelte';
  import { readable } from '#lib/features/audit/action.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed, can } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import { place } from '#lib/ui/PageHeader.svelte';
  import { chat } from './chat.svelte.ts';
  import Markdown from './Markdown.svelte';

  const t = messages('assistant.conversation', {
    log: 'Conversation', empty: 'What would you like to know?', emptyText: 'Ask about sites, logs, jobs or metrics. It only looks around by itself; changes wait for your approval.',
    you: 'You', ai: 'Assistant', thinking: 'Thinking…', answering: 'The assistant is answering.', ready: 'The answer is complete.', used: 'Looked at: {tools}', stopped: 'Stopped.', lost: 'Stopped. The next question starts a new conversation.',
    question: 'Your question', send: 'Send', stop: 'Stop', page: 'The name of this page is sent along: {page}', wrong: 'Answers are written by AI and can be wrong.', change: 'This needs a developer’s approval.', restart: 'New conversation', carry: 'Let the assistant carry on', carryText: 'I decided about your proposal. Look at the result and carry on.', settings: 'Open settings',
    provider: 'This conversation belongs to another AI provider, region or model than the one chosen now. You can read it, but not continue it.', full: 'This conversation is full. You can read it, but not continue it.', old: 'This conversation is from an older version of the panel. You can read it, but not continue it.', off: 'The assistant can’t answer at the moment, so this conversation can only be read.', fresh: 'Start a new one',
    idea1: 'Is anything wrong on this server?', idea2: 'Which jobs failed lately, and why?', idea3: 'What fills the disk?',
  });
  /** Why this can only be read, without the field for a question. */
  let { readonly }: { readonly?: NonNullable<typeof chat.closed> | 'off' | undefined } = $props();
  const IDEAS = [t('idea1'), t('idea2'), t('idea3')];
  let draft = $state('');
  /** The message whose proposal was just decided. */
  let decided = $state<number>();
  let box = $state<HTMLElement>();

  /** Follows the answer while the end is in view. */
  $effect.pre(() => {
    void [chat.messages.length, chat.messages.at(-1)?.text.length];
    if (box && box.scrollHeight - box.scrollTop - box.clientHeight < 60) void tick().then(() => box?.scrollTo({ top: box.scrollHeight }));
  });

  /** These conversations take no more questions. */
  const over = $derived(['conversation_full', 'conversation_closed', 'conversation_provider'].includes(chat.error?.code ?? ''));

  /** A question from a button on a page starts a conversation of its own. */
  $effect(() => {
    const question = assistantPanel.question;
    if (!question) return;
    untrack(() => {
      assistantPanel.question = undefined;
      chat.open();
      void ask(question);
    });
  });

  async function startOver() {
    chat.open();
    await tick();
    (document.getElementById('assistant-question') ?? document.querySelector<HTMLElement>('.side-panel'))?.focus(); // the button is gone
  }
  function send(event: Event) {
    event.preventDefault();
    const text = draft.trim();
    if (!text || chat.busy || over) return;
    draft = '';
    void ask(text);
  }
  async function ask(text: string) {
    decided = undefined;
    if (!chat.id) chat.messages = [];
    document.getElementById('assistant-question')?.focus(); // the button of an example goes away
    const answered = chat.ask(text, `Page: ${place.path} (${page.url.pathname})`.slice(0, 500));
    await tick();
    box?.scrollTo({ top: box.scrollHeight });
    if (!(await answered)) draft ||= text;
  }
</script>

<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
<div class="min-h-0 flex-1 overflow-y-auto focus-visible:-outline-offset-2" role="region" aria-label={t('log')} tabindex="0" bind:this={box}>
  {#if chat.messages.length === 0 && !readonly}<EmptyState icon="sparkles" heading="h3" title={t('empty')} text={t('emptyText')}>
    <ul class="grid justify-items-center gap-2">{#each IDEAS as idea (idea)}<li><button type="button" class="btn btn-sm h-auto min-h-7 py-1 whitespace-normal" onclick={() => ask(idea)}>{idea}</button></li>{/each}</ul>
  </EmptyState>{/if}
  <ol class="divide-y divide-border">
    {#each chat.messages as message, i (i)}
      {const writing = $derived(chat.busy && i === chat.messages.length - 1)}
      <li class="grid grid-cols-1 gap-1.5 px-3 py-3 {message.role === 'user' ? 'bg-surface-2' : ''}">
        <p class="text-xs font-semibold text-muted">{message.role === 'user' ? t('you') : t('ai')}</p>
        {#if message.role === 'user'}<p class="text-[13px] break-words whitespace-pre-wrap">{message.text}</p>
        {:else}
          {#if message.tools.length}<p class="flex items-start gap-1.5 text-xs text-subtle"><Icon name="search" class="mt-0.5 size-3" /><span>{t('used', { tools: [...new Set(message.tools)].map(readable).join(', ') })}</span></p>{/if}
          <Markdown text={message.text} />
          {#if writing && !message.text}<p class="flex items-center gap-1.5 text-[13px] text-muted"><Icon name="loader" class="spin size-3.5" /><span class="min-w-0 break-words">{message.note || t('thinking')}</span></p>{/if}
          {#each message.changes as id (id)}{#if can('developer')}<ChangeById {id} ondecided={() => (decided = i)} />{:else}<Notice>{t('change')}</Notice>{/if}{/each}
          {#if decided === i && i === chat.messages.length - 1 && !chat.busy && !over && !readonly}<div><button type="button" class="btn btn-sm" onclick={() => ask(t('carryText'))}>{t('carry')}</button></div>{/if}
          {#if message.stopped}<p class="text-xs text-muted">{chat.id ? t('stopped') : t('lost')}</p>{/if}
        {/if}
      </li>
    {/each}
  </ol>
  {#if chat.error}<div class="p-3"><Notice type="error">
    {chat.error.message}
    {#if over}<button type="button" class="btn btn-sm mt-2 flex" onclick={() => chat.open()}><Icon name="plus" />{t('restart')}</button>
    {:else if chat.error.code === 'budget_used' && allowed('updateAiSettings')}<a class="link" href="/agents/settings">{t('settings')}</a>{/if}
  </Notice></div>{/if}
</div>
<p class="sr-only" role="status">{chat.busy ? t('answering') : chat.messages.length ? t('ready') : ''}</p>
{#if readonly}
  <div class="grid shrink-0 gap-2 border-t border-border p-3">
    <Notice>{t(readonly)}</Notice>
    {#if readonly !== 'off'}<div><button type="button" class="btn btn-sm btn-primary" onclick={startOver}><Icon name="plus" />{t('fresh')}</button></div>{/if}
  </div>
{:else}
  <form class="shrink-0 border-t border-border p-3" onsubmit={send}>
    <label class="sr-only" for="assistant-question">{t('question')}</label>
    <textarea
      id="assistant-question" class="textarea" rows="2" maxlength="20000" placeholder={t('question')} bind:value={draft}
      onkeydown={(event) => event.key === 'Enter' && !event.shiftKey && !event.isComposing && send(event)}
    ></textarea>
    <div class="mt-2 flex items-end gap-3">
      <p class="min-w-0 flex-1 text-xs text-muted">{#if place.path}{t('page', { page: place.path })}.{' '}{/if}{t('wrong')}</p>
      {#if chat.busy}<button type="button" class="btn btn-sm" onclick={() => chat.stop()}><Icon name="square" />{t('stop')}</button>
      {:else}<button type="submit" class="btn btn-sm btn-primary" disabled={!draft.trim() || over}>{t('send')}</button>{/if}
    </div>
  </form>
{/if}
