<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Icon from './Icon.svelte';

  const t = messages('ui.copy', { copy: 'Copy', copied: 'Copied', failed: 'Copying was blocked by the browser. Select the text and copy it.' });
  /** `label` names what is copied for screen readers; `text` shows a word next to the icon. */
  let { value, label = t('copy'), text = false, oncopied }: { value: string; label?: string; text?: boolean; oncopied?: () => void } = $props();
  let copied = $state(false);

  async function copy() {
    try {
      await navigator.clipboard.writeText(value);
      copied = true;
      oncopied?.();
      setTimeout(() => (copied = false), 2000);
    } catch {
      toast(t('failed'), { type: 'warning' });
    }
  }
</script>

<button type="button" class="btn btn-sm {text ? '' : 'btn-ghost btn-icon'}" aria-label={text ? undefined : label} title={text ? undefined : label} onclick={copy}>
  <Icon name={copied ? 'check' : 'copy'} />{#if text}{copied ? t('copied') : label}{/if}
</button>
<span class="sr-only" role="status">{copied ? t('copied') : ''}</span>
