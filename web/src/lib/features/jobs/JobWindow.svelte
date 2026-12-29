<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import { jobWindow } from '#lib/jobs.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import JobView from './JobView.svelte';

  const t = messages('jobs.window', { title: 'Installation', background: 'It goes on when you close this window. The log stays under Jobs.', close: 'Close' });
  let { id }: { id: number } = $props();
  const close = () => (jobWindow.id = undefined);
</script>

<Dialog title={jobWindow.title ?? t('title')} size="log" onclose={close}>
  <div class="flex h-[60dvh] flex-col"><JobView {id} /></div>
  {#snippet footer()}
    <p class="me-auto self-center text-xs text-muted">{t('background')}</p>
    <button type="button" class="btn" onclick={close}>{t('close')}</button>
  {/snippet}
</Dialog>
