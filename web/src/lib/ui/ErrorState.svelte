<script lang="ts">
  import { ApiError } from '#lib/api/client.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { errorText } from '#lib/toast.svelte.ts';
  import Icon from './Icon.svelte';

  const t = messages('ui.error', { title: 'This could not be loaded', retry: 'Try again', forbidden: 'You have no access to this' });
  let { error, retry }: { error: unknown; retry?: () => void } = $props();
  const forbidden = $derived(error instanceof ApiError && error.status === 403);
</script>

<div role="alert" class="flex flex-col items-center gap-1 px-4 py-10 text-center">
  <Icon name={forbidden ? 'lock' : 'circle-alert'} class="size-6 {forbidden ? 'text-subtle' : 'text-danger'}" />
  <h2 class="mt-1 text-[15px] font-semibold">{forbidden ? t('forbidden') : t('title')}</h2>
  <p class="max-w-md text-[13px] text-muted">{errorText(error)}</p>
  {#if retry && !forbidden}<button type="button" class="btn btn-sm mt-3" onclick={retry}><Icon name="refresh" />{t('retry')}</button>{/if}
</div>
