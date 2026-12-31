<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';

  const t = messages('coding.helpers.notes', {
    plan: 'Each question uses up the plan or the key with which you signed in to that agent in this workspace.',
    limits: 'A helper can’t ask on. In this workspace there is one question at a time, of at most 10 minutes, and 30 a day. That prevents loops and accidents; it is no wall between the agents, because they share one user.',
    restart: 'Agents that are open now know of a change only after a restart.',
  });
</script>

<ul class="grid list-disc gap-1 ps-4"><li>{t('plan')}</li><li>{t('limits')}</li><li>{t('restart')}</li></ul>
