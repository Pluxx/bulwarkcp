<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import Countdown from '#lib/ui/Countdown.svelte';
  import { trial } from './trial.svelte.ts';

  const t = messages('firewall.trial', {
    title: 'Does everything still work?', text: 'The new rules are active on trial. Open your sites and services in another tab or on another device. If you do nothing, the previous rules come back by themselves.',
    left: 'one second left|{count} seconds left', read: 'One second left to keep the new firewall rules|{count} seconds left to keep the new firewall rules', readOther: 'Firewall rules on trial: one second left|Firewall rules on trial: {count} seconds left',
    keep: 'Keep the new rules', keeping: 'Keeping…', back: 'Do not keep them', offline: 'The server does not answer. The panel keeps trying. If the new rules are the reason, wait: the previous ones come back when the time is over.',
    banner: 'New rules are on trial.', bannerBack: 'The previous ones come back when the time is over.', other: 'Somebody is trying new rules. Only the tab that applied them can keep them.',
  });
</script>

<Countdown {trial} texts={{
  title: t('title'), text: t('text'), keep: t('keep'), keeping: t('keeping'), back: t('back'), offline: t('offline'), banner: t('banner'), bannerBack: t('bannerBack'), other: t('other'),
  left: (count) => t('left', { count }), read: (count) => t('read', { count }), readOther: (count) => t('readOther', { count }),
}} />
