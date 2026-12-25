<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { errorText } from '#lib/toast.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import TextArea from '#lib/ui/TextArea.svelte';
  import AiGate from './AiGate.svelte';

  const t = messages('assistant.draft', {
    describe: 'Describe it', label: 'What do you need?', help: 'In your own words. Leave out passwords.', create: 'Create draft', busy: 'Writing a draft…',
    filled: 'The draft is in the form. Check it before you save.', ai: 'Written by AI, it can be wrong.', bad: 'This draft can’t be used: {problem}',
  });
  type Props = { kind: Schemas['AiDraftInput']['kind']; siteId?: number | undefined; /** Puts a draft into the form. The server has checked it. */ onvalue: (value: string) => void };
  /** Turns a description into a draft for the form around it. Nothing while the assistant is off. */
  let { kind, siteId, onvalue }: Props = $props();
  let open = $state(false);
  let text = $state('');
  let busy = $state(false);
  let draft = $state.raw<Schemas['AiDraft']>();
  let failure = $state<string>();

  async function create() {
    if (!text.trim() || busy) return;
    busy = true;
    draft = failure = undefined;
    try {
      draft = await ok(api.POST('/ai/draft', { body: { kind, text, ...(siteId && { site_id: siteId }) } }));
      if (draft.valid) onvalue(draft.value);
    } catch (error) {
      failure = errorText(error) ?? undefined;
    }
    busy = false;
  }
</script>

{#if allowed('draftConfig')}
  <div>
    <button type="button" class="btn btn-sm" aria-expanded={open} onclick={() => (open = !open)}><Icon name="sparkles" />{t('describe')}</button>
    {#if open}
      <div class="mt-2 rounded-md border border-border bg-surface-2">
        <AiGate>
          <div class="grid gap-3 p-3">
            <TextArea
              label={t('label')} help={t('help')} rows={2} maxlength={2000} bind:value={text}
              onkeydown={(event) => { if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) { event.preventDefault(); void create(); } }}
            />
            <div><button type="button" class="btn btn-sm" disabled={busy || !text.trim()} onclick={create}>{#if busy}<Icon name="loader" class="spin" />{/if}{t('create')}</button></div>
            <div role="status" class="text-[13px] empty:hidden">
              {#if busy}{t('busy')}{:else if failure}<Notice type="error">{failure}</Notice>
              {:else if draft?.valid}<p class="font-medium">{t('filled')}</p><p class="mt-1 break-words">{draft.explanation}</p><p class="mt-1 text-xs text-muted">{t('ai')}</p>
              {:else if draft}<Notice type="warning">{t('bad', { problem: draft.problem })}{#if draft.explanation}<p class="mt-1 break-words">{draft.explanation}</p>{/if}</Notice>{/if}
            </div>
          </div>
        </AiGate>
      </div>
    {/if}
  </div>
{/if}
