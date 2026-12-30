<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import Notice from '#lib/ui/Notice.svelte';
  import { pushWishes } from './wishes.svelte.ts';

  const t = messages('coding.push', {
    help: 'Sent through the push service of your browser’s vendor, encrypted, and only to browsers where you turn it on. It ends when you sign out.',
    impossible: 'This needs a certificate that the browser trusts. On an iPhone or iPad, add the panel to the home screen first.',
    denied: 'The browser blocks notifications of this panel. Allow them in the site settings, next to the address, and turn this on again.',
  });
</script>

<p class="text-xs text-muted">{pushWishes.possible ? t('help') : t('impossible')}</p>
{#if pushWishes.denied}<Notice type="warning">{t('denied')}</Notice>{/if}
