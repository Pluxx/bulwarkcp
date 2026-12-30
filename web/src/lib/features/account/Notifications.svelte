<script lang="ts">
  import PushHelp from '#lib/features/notifications/PushHelp.svelte';
  import TopicSwitch from '#lib/features/notifications/TopicSwitch.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { feature } from '#lib/session.svelte.ts';
  import Section from '#lib/ui/Section.svelte';

  const t = messages('notifications', {
    title: 'Notifications in this browser', text: 'Also when the panel is closed.',
    alerts: 'Alerts', alertsText: 'Warnings and critical ones. Muted alerts wait until the mute ends.',
    jobs: 'My jobs', jobsText: 'When one ends that you started, if it failed or took longer than 20 seconds. Not while you look at the panel.',
    agents: 'Coding agents that wait for me',
  });
</script>

<Section title={t('title')} text={t('text')}>
  <div class="grid gap-4 p-4">
    <TopicSwitch topic="alerts" label={t('alerts')} text={t('alertsText')} />
    <TopicSwitch topic="jobs" label={t('jobs')} text={t('jobsText')} />
    {#if feature('coding')}<TopicSwitch topic="agents" label={t('agents')} />{/if}
    <PushHelp />
  </div>
</Section>
