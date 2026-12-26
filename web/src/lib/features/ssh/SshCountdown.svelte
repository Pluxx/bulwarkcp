<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import Command from '#lib/ui/Command.svelte';
  import Countdown from '#lib/ui/Countdown.svelte';
  import { command, inputOf, testUser, type Ssh } from './ssh.ts';
  import { trial } from './trial.svelte.ts';

  const t = messages('ssh.trial', {
    title: 'Can you still sign in?', text: 'Keep the terminal that you have open. Open a second one and sign in there:', left: 'one second left|{count} seconds left',
    read: 'One second left to keep the new SSH settings|{count} seconds left to keep the new SSH settings', readOther: 'SSH settings on trial: one second left|SSH settings on trial: {count} seconds left',
    keep: 'Keep the new settings', keeping: 'Keeping…', back: 'Do not keep them', offline: 'The server does not answer. The panel keeps trying. The previous settings come back when the time is over.',
    banner: 'New SSH settings are on trial.', bannerBack: 'The previous ones come back when the time is over.', other: 'Somebody is trying new SSH settings. Only the tab that made the change can keep it.',
  });
  let { ssh }: { ssh: Ssh } = $props();
</script>

<Countdown {trial} texts={{
  title: t('title'), text: t('text'), keep: t('keep'), keeping: t('keeping'), back: t('back'), offline: t('offline'), banner: t('banner'), bannerBack: t('bannerBack'), other: t('other'),
  left: (count) => t('left', { count }), read: (count) => t('read', { count }), readOther: (count) => t('readOther', { count }),
}}><Command value={command('ssh', ssh.port, testUser(ssh.admins, inputOf(ssh)))} /></Countdown>
