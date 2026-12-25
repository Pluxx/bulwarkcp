<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import CopyButton from '#lib/ui/CopyButton.svelte';

  const t = messages('settings.tunnel', { text: 'An SSH tunnel always works, whatever is set here. Run this on your computer, with your user and the address of the server:', then: 'Then open', copy: 'Copy command' });
  // On the server "localhost" could mean ::1, where another user may listen. On this computer it stays: passkeys need a name.
  const COMMAND = 'ssh -L 8443:127.0.0.1:8443 -L 8444:127.0.0.1:844 <user>@<server>';
</script>

<p class="text-[13px] text-muted">{t('text')}</p>
<div class="mt-2 flex items-center gap-1 rounded-md border border-border bg-surface-2 ps-3 pe-1">
  <code class="min-w-0 flex-1 py-1.5 text-xs break-words">{COMMAND}</code><CopyButton value={COMMAND} label={t('copy')} />
</div>
<p class="mt-2 text-[13px] text-muted">{t('then')} <code class="text-xs">http://localhost:8443</code></p>
