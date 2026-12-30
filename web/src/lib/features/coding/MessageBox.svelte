<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import { session } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import TextArea from '#lib/ui/TextArea.svelte';
  import { loadPrompts, storePrompts, withPrompt } from './input.ts';

  const t = messages('coding.message', {
    toggle: 'Message', label: 'Message to the program', help: 'Ctrl+Enter sends.', send: 'Send', save: 'Save', saved: 'Saved prompts', remove: 'Delete saved prompt: {prompt}',
  });
  let { disabled, onsend }: { disabled: boolean; onsend: (text: string) => void } = $props();
  const uid = $props.id();
  let shown = $state(false);
  let text = $state('');
  const user = session.user!.id;
  let prompts = $state.raw(loadPrompts(user));

  function keep(list: string[]) {
    prompts = list;
    storePrompts(user, list);
  }
  function send() {
    if (disabled || !text.trim()) return;
    onsend(text);
    text = '';
  }
  function onkeydown(event: KeyboardEvent) {
    if (event.key !== 'Enter' || !(event.ctrlKey || event.metaKey)) return;
    event.preventDefault();
    send();
  }
</script>

<button type="button" class="btn btn-sm justify-self-start" aria-expanded={shown} aria-controls={shown ? uid : undefined} onclick={() => (shown = !shown)}><Icon name="message" />{t('toggle')}</button>
{#if shown}
  <div id={uid} class="card grid gap-3 p-3">
    <TextArea label={t('label')} help={t('help')} bind:value={text} {onkeydown} rows={4} />
    <div class="flex flex-wrap justify-end gap-2">
      <button type="button" class="btn btn-sm" disabled={!text.trim()} onclick={() => keep(withPrompt(prompts, text))}><Icon name="save" />{t('save')}</button>
      <button type="button" class="btn btn-sm btn-primary" disabled={disabled || !text.trim()} onclick={send}>{t('send')}</button>
    </div>
    {#if prompts.length}
      <ul class="max-h-48 divide-y divide-border overflow-y-auto border-t border-border" aria-label={t('saved')}>
        {#each prompts as prompt (prompt)}
          <li class="flex items-center gap-2 py-1">
            <button type="button" class="min-h-8 min-w-0 flex-1 truncate rounded-sm px-2 text-start text-[13px] hover:bg-surface-3" onclick={() => (text = prompt)}>{prompt}</button>
            <button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('remove', { prompt: prompt.slice(0, 60) })} onclick={() => keep(prompts.filter((one) => one !== prompt))}><Icon name="x" /></button>
          </li>
        {/each}
      </ul>
    {/if}
  </div>
{/if}
