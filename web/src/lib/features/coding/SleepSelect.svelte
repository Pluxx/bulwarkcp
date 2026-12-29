<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import Select from '#lib/ui/Select.svelte';

  const t = messages('coding.sleep', { label: 'Goes to sleep after', minutes: '{count} minutes', hours: 'one hour|{count} hours', never: 'Never' });
  let { value = $bindable(), help }: { value: number; help: string } = $props();
  const options = [{ value: 15, label: t('minutes', { count: 15 }) }, ...[1, 4, 12].map((count) => ({ value: count * 60, label: t('hours', { count }) })), { value: 0, label: t('never') }];
</script>

<Select label={t('label')} {help} bind:value {options} />
