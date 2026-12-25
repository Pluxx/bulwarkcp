<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import { noticesOf, type AiProvider } from './providers.ts';

  const t = messages('ai.consent', {
    agree: 'I agree that this data is sent to {name}', agreeOwn: 'I agree that this data is sent to {address}', sent: 'What is sent', there: 'What happens there', about: '{name}: {notice}', again: 'The consent counts for one provider, region and address. Give it again for the new choice.',
  });
  type Props = {
    checked: boolean;
    /** What the panel sends for this purpose. */
    sends: string;
    provider: AiProvider;
    models: readonly string[];
    /** It was taken back, because the choice above changed. */
    again?: boolean;
    disabled?: boolean;
    error?: string | undefined;
  };
  /** The consent together with everything it is about. */
  let { checked = $bindable(), sends, provider, models, again = false, disabled = false, error }: Props = $props();
</script>

<div class="grid gap-3">
  <dl class="grid max-w-prose gap-3 text-[13px]">
    <div><dt class="font-medium">{t('sent')}</dt><dd class="text-muted">{sends}</dd></div>
    <div><dt class="font-medium">{t('there')}</dt>{#each noticesOf(provider, models) as { name, notice } (name)}<dd class="text-muted">{name ? t('about', { name, notice }) : notice}</dd>{/each}</div>
  </dl>
  <div role="status" class="empty:hidden">{#if again && !checked}<Notice type="warning">{t('again')}</Notice>{/if}</div>
  <Checkbox label={provider.own ? t('agreeOwn', { address: provider.base_url || provider.name }) : t('agree', { name: provider.name })} bind:checked {disabled} />
  {#if error}<Notice type="error">{error}</Notice>{/if}
</div>
