<script lang="ts">
  import { onMount } from 'svelte';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { maskEmails } from '#lib/mask.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SearchField from '#lib/ui/SearchField.svelte';
  import Select from '#lib/ui/Select.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import Time from '#lib/ui/Time.svelte';
  import type { Tool } from '../queries.ts';
  import { refreshBoard } from './actions.ts';
  import AgentField from './AgentField.svelte';
  import { httpsLink, sourceName, usualAgent, type Card, type Source } from './board.ts';

  const t = messages('coding.board.issues', {
    title: 'Get issues', from: 'From', fetch: 'Get issues', again: 'Get them again', connect: 'Connect another repository', ask: 'Choose a repository and get its issues. The panel only looks when you ask.', loading: 'The issues are being loaded', none: 'No open issues', noneText: 'This repository has no open issue that can be read here.',
    list: 'Open issues', search: 'Search the issues', noHit: 'No issue has these words.', there: 'On the board', open: 'Open issue {number}', newTab: '(opens in a new tab)', more: 'There may be older ones, which are not shown.', count: '{chosen} chosen, 20 at most',
    addNone: 'Add to the board', add: 'Add 1 to the board|Add {count} to the board', added: '1 task is in “To do” now. It hasn’t started.|{count} tasks are in “To do” now. None has started.', stopped: '1 issue was added, then it stopped:|{count} issues were added, then it stopped:', stoppedAtOnce: 'No issue was added:', cancel: 'Cancel', close: 'Close',
  });
  /** As in the API. */
  const MOST = 20;
  let { sources, cards, tools, onconnect, onclose }: { sources: Source[]; cards: Card[]; tools: Tool[]; onconnect: () => void; onclose: () => void } = $props();
  // The newest connection, which may have been made a moment ago.
  // svelte-ignore state_referenced_locally
  let from = $state(sources.at(-1)!.id);
  // svelte-ignore state_referenced_locally
  let tool = $state(usualAgent(tools, cards.toSorted((a, b) => b.id - a.id)[0]?.tool));
  let loading = $state(false);
  let failure = $state.raw<unknown>();
  let found = $state.raw<Schemas['IssueList']>();
  let picked = $state<number[]>([]);
  let words = $state('');
  let stopped = $state.raw<Schemas['ImportResult']>();

  async function load() {
    if (loading) return;
    const asked = from;
    [loading, failure, found, picked, words, stopped] = [true, undefined, undefined, [], '', undefined];
    try {
      found = await ok(api.POST('/coding/sources/{id}/issues', { params: { path: { id: asked } } }));
    } catch (error) {
      failure = error;
    }
    loading = false;
  }
  // The click that opened this dialog has asked already, unless there is something to choose.
  onMount(() => void (sources.length === 1 && load()));

  /** Also those that were added since the list was loaded. */
  const known = $derived(new Set(cards.map(({ link }) => link).filter(Boolean)));
  const isThere = ({ card_id, link }: Schemas['BoardIssue']) => known.has(link) || (card_id > 0 && cards.some(({ id }) => id === card_id));
  const shown = $derived((found?.issues ?? []).filter(({ title, number }) => `#${number} ${title}`.toLowerCase().includes(words.trim().toLowerCase())));
  /** In the order of the list. */
  const chosen = $derived((found?.issues ?? []).filter((issue) => picked.includes(issue.number) && !isThere(issue)).map(({ number }) => number));

  /** One by one: a group would forget what the search hides. */
  const toggle = (number: number) => (picked = picked.includes(number) ? picked.filter((one) => one !== number) : [...picked, number]);

  const form = new Form(async () => {
    if (!chosen.length) return;
    const result = await ok(api.POST('/coding/sources/{id}/cards', { params: { path: { id: from } }, body: { numbers: chosen, tool } }));
    await refreshBoard();
    if (result.problem) return void (stopped = result);
    toast(t('added', { count: result.added }), { type: 'success' });
    onclose();
  });
</script>

<Dialog title={t('title')} size="lg" {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    {#if stopped}<div role="alert"><Notice type="warning"><p class="font-semibold">{stopped.added ? t('stopped', { count: stopped.added }) : t('stoppedAtOnce')}</p><p>{stopped.problem}</p></Notice></div>{/if}
    <div class="flex flex-wrap items-end gap-2">
      <Select label={t('from')} class="flex-1 basis-56" bind:value={() => from, (id) => ([from, found, failure] = [id, undefined, undefined])} disabled={loading} options={sources.map((source) => ({ value: source.id, label: sourceName(source) }))} />
      <button type="button" class="btn" aria-busy={loading} onclick={load}><Icon name={loading ? 'loader' : 'refresh'} class={loading ? 'spin' : ''} />{t(found ? 'again' : 'fetch')}</button>
    </div>
    <p class="text-[13px]"><button type="button" class="link" onclick={onconnect}>{t('connect')}</button></p>

    {#if loading}<div role="status"><span class="sr-only">{t('loading')}</span><Skeleton rows={5} /></div>
    {:else if failure}<ErrorState error={failure} retry={load} />
    {:else if !found}<p class="text-[13px] text-muted">{t('ask')}</p>
    {:else if !found.issues.length}<EmptyState icon="circle-check" title={t('none')} text={t('noneText')} heading="h3" />
    {:else}
      <div class="grid gap-2">
        {#if found.issues.length > 10}<!-- Enter would add what is chosen. --><div role="none" onkeydown={(event) => event.key === 'Enter' && event.preventDefault()}><SearchField label={t('search')} bind:value={words} class="w-full" /></div>{/if}
        {#if shown.length}
          <!-- Titles from outside: always plain text. -->
          <ul class="divide-y divide-border rounded-lg border border-border" aria-label={t('list')}>
            {#each shown as issue (issue.number)}
              {const there = $derived(isThere(issue))}
              {const link = $derived(httpsLink(issue.link))}
              <li class="flex items-start gap-3 px-3 py-2.5 text-[13px]">
                <span class="flex h-6 items-center"><input id="issue-{issue.number}" type="checkbox" class="checkbox" checked={picked.includes(issue.number)} onchange={() => toggle(issue.number)} disabled={there || (chosen.length >= MOST && !picked.includes(issue.number))} /></span>
                <div class="min-w-0 flex-1">
                  <label for="issue-{issue.number}" class="block min-h-6 py-0.5 font-medium [overflow-wrap:anywhere]">{maskEmails(issue.title)}</label>
                  <p class="flex flex-wrap items-center gap-x-2 text-xs text-muted">
                    {#if link}<a class="link" href={link} target="_blank" rel="noopener noreferrer" aria-label="{t('open', { number: `#${issue.number}` })} {t('newTab')}">#{issue.number}</a>{:else}<span>#{issue.number}</span>{/if}
                    <span class="[overflow-wrap:anywhere]">{maskEmails(issue.author)}</span><Time at={issue.created_at} />
                    {#if there}<span class="badge"><Icon name="check" />{t('there')}</span>{/if}
                  </p>
                </div>
              </li>
            {/each}
          </ul>
        {:else}<p class="text-[13px] text-muted">{t('noHit')}</p>{/if}
        <p class="flex flex-wrap justify-between gap-x-4 text-xs text-muted"><span role="status">{t('count', { chosen: chosen.length })}</span>{#if found.more}<span>{t('more')}</span>{/if}</p>
      </div>
      <AgentField bind:value={tool} {tools} error={undefined} />
    {/if}
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t(stopped ? 'close' : 'cancel')}</button>
    {#if found?.issues.length}<SubmitButton label={chosen.length ? t('add', { count: chosen.length }) : t('addNone')} busy={form.busy} disabled={!chosen.length} />{/if}
  {/snippet}
</Dialog>
