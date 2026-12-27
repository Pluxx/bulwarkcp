<script lang="ts">
  import { duration } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Menu from '#lib/ui/Menu.svelte';
  import { PACES, refresh, type Pace } from './refresh.svelte.ts';

  const t = messages('overview.refresh', { label: 'Update automatically: {every}', off: 'Off' });
  const name = (pace: Pace) => (pace ? duration(pace) : t('off'));
</script>

<Menu label={t('label', { every: name(refresh.every) })} class="btn btn-sm" items={PACES.map((pace) => ({ label: name(pace), checked: refresh.every === pace, run: () => refresh.set(pace) }))}>
  {#snippet trigger()}<Icon name="refresh" /><span class="tabular-nums">{name(refresh.every)}</span>{/snippet}
</Menu>
