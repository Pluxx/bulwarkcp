<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import DraftBox from '#lib/features/assistant/DraftBox.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import CodeEditor from '#lib/ui/CodeEditor.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import type { Finding } from './stack.ts';

  const t = messages('docker.compose', {
    title: 'Compose file', check: 'Check file', clean: 'Nothing to complain about.', blocking: 'One problem has to be fixed first.|{count} problems have to be fixed first.', hints: 'One suggestion. It does not stop you.|{count} suggestions. They do not stop you.', must: 'Must fix', hint: 'Suggestion', service: 'Service {name}:', results: 'Results of the check', stale: 'The file changed since the check.',
  });
  let { value = $bindable(), error }: { value: string; error?: string } = $props();
  let checked = $state.raw<{ text: string; findings: Finding[] }>();
  let busy = $state(false);
  const blocking = $derived(checked?.findings.filter((finding) => finding.blocking).length ?? 0);
  const sorted = $derived([...(checked?.findings ?? [])].sort((a, b) => Number(b.blocking) - Number(a.blocking)));

  /** False when the server refuses the file as it is, or could not look at it. */
  export async function check(): Promise<boolean> {
    busy = true;
    const text = value;
    const worked = await attempt(async () => (checked = { text, ...(await ok(api.POST('/compose/check', { body: { compose: text } }))) }));
    busy = false;
    return worked && blocking === 0;
  }
</script>

<section class="grid gap-2" aria-label={t('title')}>
  <div class="flex items-center gap-2">
    <h2 class="min-w-0 flex-1 text-[15px] font-semibold">{t('title')}</h2>
    <button type="button" class="btn btn-sm" disabled={busy || !value.trim()} onclick={check}><Icon name={busy ? 'loader' : 'list-checks'} class={busy ? 'spin' : ''} />{t('check')}</button>
  </div>
  <DraftBox kind="compose" onvalue={(draft) => (value = draft)} />
  {#if error}<p class="flex items-start gap-1 text-xs text-danger" role="alert"><Icon name="circle-alert" class="mt-px size-3.5" />{error}</p>{/if}
  <CodeEditor label={t('title')} language="yaml" class="h-96" bind:value onsave={() => void check()} />
  <div aria-live="polite">
    {#if checked}
      <p class="flex items-start gap-1.5 text-[13px]">
        <Icon name={blocking ? 'circle-x' : 'circle-check'} class="mt-0.5 {blocking ? 'text-danger' : 'text-success'}" />
        <span>{blocking ? t('blocking', { count: blocking }) : checked.findings.length ? t('hints', { count: checked.findings.length }) : t('clean')} {#if checked.text !== value}<span class="text-muted">{t('stale')}</span>{/if}</span>
      </p>
    {/if}
  </div>
  {#if sorted.length}
    <ul class="divide-y divide-border rounded-md border border-border" aria-label={t('results')}>
      {#each sorted as finding, i (i)}
        <li class="flex items-start gap-2 px-3 py-2 text-[13px]">
          <span class="badge mt-px {finding.blocking ? 'badge-danger' : 'badge-warning'}"><Icon name={finding.blocking ? 'x' : 'triangle-alert'} />{finding.blocking ? t('must') : t('hint')}</span>
          <span class="min-w-0 break-words">{#if finding.service}<strong class="font-medium">{t('service', { name: finding.service })}</strong>{' '}{/if}{finding.message}</span>
        </li>
      {/each}
    </ul>
  {/if}
</section>
