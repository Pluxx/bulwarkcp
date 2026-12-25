<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import CopyButton from '#lib/ui/CopyButton.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import { otherNotes, setupPort, tunnelCommand, type Port, type Recipe } from './stack.ts';

  const t = messages('docker.notes', {
    title: 'Good to know', visitor: 'Whoever opens this app first becomes its admin', visitorText: 'Finish its setup through an SSH tunnel before you connect a domain. Otherwise a stranger can take it over.', after: 'After you create the stack, run this on your computer, with your user and the address of the server:', now: 'Run this on your computer, with your user and the address of the server:',
    open: 'Then open {url} and create your account.', copy: 'Copy command', finished: 'I have finished the setup', generated: 'The panel generates the password for the first sign-in. Once the stack exists, look it up there under More actions, Show passwords.', look: 'The password for the first sign-in was generated.', show: 'Show passwords',
  });
  /** With `stackId` it is about a stack that exists, without it about one to be created. */
  let { recipe, ports, stackId, onpasswords }: { recipe: Recipe; ports: Port[]; stackId?: number; onpasswords?: () => void } = $props();
  const port = $derived(setupPort(ports));
  const command = $derived(port && tunnelCommand(port));
  const doneKey = $derived(`bcp.stack.${stackId}.setup`);
  // The panel cannot see whether the setup is finished, so each browser keeps what its user said.
  let finished = $derived(stackId !== undefined && stored(doneKey));

  function stored(key: string): boolean {
    try {
      return localStorage.getItem(key) === 'done';
    } catch {
      return false;
    }
  }
  function finish() {
    finished = true;
    try {
      localStorage.setItem(doneKey, 'done');
    } catch {
      // The warning comes back on the next visit.
    }
  }
  const warns = $derived(recipe.first_login === 'first_visitor' && !finished);
  const notes = $derived(warns ? otherNotes(recipe.notes) : recipe.notes);
</script>

{#if warns}
  <Notice type="warning">
    <p class="font-semibold">{t('visitor')}</p>
    <p class="mt-0.5">{t('visitorText')}</p>
    {#if command}
      <p class="mt-2">{stackId === undefined ? t('after') : t('now')}</p>
      <div class="mt-1.5 flex items-center gap-1 rounded-md border border-border bg-surface-2 ps-3 pe-1"><code class="min-w-0 flex-1 py-1.5 text-xs break-words">{command}</code><CopyButton value={command} label={t('copy')} /></div>
      <p class="mt-1.5 break-words">{t('open', { url: `http://localhost:${port}` })}</p>
    {/if}
    {#if stackId !== undefined}<button type="button" class="btn btn-sm mt-2" onclick={finish}><Icon name="check" />{t('finished')}</button>{/if}
  </Notice>
{:else if recipe.first_login === 'generated'}
  <Notice>
    {#if onpasswords}<div class="flex flex-wrap items-center gap-x-3 gap-y-2"><span class="min-w-0 flex-1 basis-60">{t('look')}</span><button type="button" class="btn btn-sm" onclick={onpasswords}><Icon name="eye" />{t('show')}</button></div>{:else}{t('generated')}{/if}
  </Notice>
{/if}
{#if notes.length}
  <section aria-labelledby="recipe-notes">
    <h2 id="recipe-notes" class="text-[15px] font-semibold">{t('title')}</h2>
    <ul class="mt-1 grid list-disc gap-1 ps-5 text-[13px] text-muted">{#each notes as note (note)}<li class="break-words">{note}</li>{/each}</ul>
  </section>
{/if}
