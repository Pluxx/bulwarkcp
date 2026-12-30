<script lang="ts">
  import PushHelp from '#lib/features/notifications/PushHelp.svelte';
  import { pushWishes } from '#lib/features/notifications/wishes.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Switch from '#lib/ui/Switch.svelte';

  const t = messages('coding.pushSwitch', { label: 'Notify me when an agent waits' });
</script>

<div class="grid gap-1">
  <div class="flex flex-wrap items-center gap-2 text-[13px]">
    <span aria-hidden="true">{t('label')}</span>
    <Switch label={t('label')} checked={pushWishes.current.agents} disabled={!pushWishes.possible || pushWishes.busy} onchange={(wish) => pushWishes.change('agents', wish)} />
  </div>
  <PushHelp />
</div>
