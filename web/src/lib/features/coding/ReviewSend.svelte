<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextArea from '#lib/ui/TextArea.svelte';
  import { consoleName, type Console, type Tool } from './queries.ts';
  import { leadText, listOf, messageRoom, withLead, type Finding } from './review.ts';

  const t = messages('coding.reviewSend', {
    title: 'Send to the agent', console: 'Console', into: 'The message goes into the console {name}.', begin: 'It always begins with this:', text: 'Findings', tooLong: 'One finding didn’t fit into the message. It stays chosen for the next one.|{count} findings didn’t fit into the message. They stay chosen for the next one.',
    empty: 'Enter a text.', send: 'Send', cancel: 'Cancel',
  });
  type Props = { consoles: Console[]; tools: Tool[]; findings: Finding[]; /** With the number of findings that the text began with. */ onsent: (console: Console, count: number) => unknown; onclose: () => void };
  let { consoles, tools, findings, onsent, onclose }: Props = $props();
  const room = messageRoom();
  // The dialog lives as long as its question.
  // svelte-ignore state_referenced_locally
  const { text: prepared, count } = listOf(findings, room);
  // svelte-ignore state_referenced_locally
  const left = findings.length - count;
  let text = $state(prepared);
  // svelte-ignore state_referenced_locally
  let chosen = $state(consoles[0]!.id);

  const form = new Form(async () => {
    if (!form.check({ text: !text.trim() && t('empty') })) return;
    await ok(api.POST('/coding/consoles/{id}/text', { params: { path: { id: chosen } }, body: { text: withLead(text.trim()) } }));
    onsent(consoles.find(({ id }) => id === chosen)!, count);
  }, ['text']);
</script>

<Dialog title={t('title')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    {#if left}<Notice type="info">{t('tooLong', { count: left })}</Notice>{/if}
    {#if consoles.length > 1}<Select label={t('console')} bind:value={chosen} options={consoles.map((console) => ({ value: console.id, label: consoleName(tools, console) }))} />
    {:else}<p class="text-[13px]">{t('into', { name: consoleName(tools, consoles[0]!) })}</p>{/if}
    <div class="text-[13px]"><p class="text-muted">{t('begin')}</p><p>{leadText()}</p></div>
    <TextArea label={t('text')} rows={8} maxlength={room} required bind:value={text} error={form.field('text')} />
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('send')} busy={form.busy} />
  {/snippet}
</Dialog>
