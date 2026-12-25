<script lang="ts">
  import type { Schemas } from '#lib/api/types.ts';
  import ModuleNotice from '#lib/features/ai/ModuleNotice.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import State from '#lib/ui/State.svelte';
  import Time from '#lib/ui/Time.svelte';
  import CountTable from './CountTable.svelte';
  import { SIGN } from './logcheck.ts';

  const t = messages('logcheck.ai', {
    title: 'What the AI says', origin: 'Written by the model {model}, which only saw the numbers. It can be wrong, and it changes nothing on the server.', verdict: 'Its assessment:', ok: 'Nothing unusual', suspicious: 'Worth a look', critical: 'Needs attention now', none: 'It added no findings.', about: 'Numbers of finding {number}',
    off: 'The AI wasn’t asked about this check. It is asked at most four times a day.', byHand: 'Checks started by hand don’t ask the AI. The next planned check does.', paused: 'The AI is switched on but isn’t asked. It needs a provider with a key, a model and the consent of an owner.', waiting: 'Waiting for the answer. The fixed rules have judged already.', again: 'No answer after one try. The next one:|No answer after {count} tries. The next one:', failed: 'The AI didn’t answer after one try.|The AI didn’t answer after {count} tries.', rules: 'The result above comes from the fixed rules alone.',
  });
  /** Everything here comes from a model and is marked as such. Nothing while the AI is off and wasn't asked. */
  let { page, check }: { page: Schemas['LogCheckPage']; check: Schemas['LogCheck'] } = $props();
  const state = $derived(check.result.ai_state);
  const ai = $derived(check.ai);
</script>

{#if page.settings.ai || state !== 'off'}
  <Section title={t('title')} text={state === 'done' && ai ? t('origin', { model: ai.model }) : undefined}>
    {#if page.settings.ai && !page.ai_ready}
      <div class="px-4 pb-4">{#if page.module !== 'ready'}<ModuleNotice state={page.module} />{:else}<Notice type="warning">{t('paused')}</Notice>{/if}</div>
    {/if}
    {#if state === 'done' && ai}
      <p class="flex flex-wrap items-center gap-2 px-4 pb-3 text-[13px]">{t('verdict')} {#if ai.verdict}<State state={SIGN[ai.verdict]} label={t(ai.verdict)} />{/if}</p>
      <ul class="divide-y divide-border border-t border-border">
        {#each ai.findings as finding, i (i)}
          <li>
            <blockquote class="flex max-w-prose items-start gap-2 px-4 py-3 text-[13px]"><Icon name="sparkles" class="mt-0.5 text-muted" /><p class="min-w-0 break-words">{finding.note}</p></blockquote>
            {#if finding.counts.length}<CountTable label={t('about', { number: i + 1 })} counts={finding.counts} />{/if}
          </li>
        {:else}<li class="px-4 py-3 text-[13px] text-muted">{t('none')}</li>{/each}
      </ul>
    {:else if state === 'waiting'}
      <div class="grid gap-1 px-4 pb-4 text-[13px]">
        {#if ai?.tries && ai.next_at}<p>{t('again', { count: ai.tries })} <Time at={ai.next_at} exact /></p>{#if ai.message}<p class="text-muted">{ai.message}</p>{/if}
        {:else}<p class="flex items-center gap-2"><Icon name="circle-dashed" class="text-muted" />{t('waiting')}</p>{/if}
      </div>
    {:else if state === 'failed'}
      <div class="px-4 pb-4"><Notice type="warning"><p class="font-medium">{t('failed', { count: ai?.tries ?? 1 })}</p>{#if ai?.message}<p>{ai.message}</p>{/if}<p>{t('rules')}</p></Notice></div>
    {:else if page.ai_ready}<p class="px-4 pb-4 text-[13px] text-muted">{t(check.result.planned ? 'off' : 'byHand')}</p>{/if}
  </Section>
{/if}
