<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';

  const t = messages('ui.switch', { on: 'On', off: 'Off' });
  /** For settings that act at once. `onchange` gets the wish; `checked` follows when the server agrees. */
  let { label, checked, disabled = false, onchange }: { label: string; checked: boolean; disabled?: boolean; onchange: (checked: boolean) => void } = $props();
</script>

<label class="inline-flex min-h-6 items-center gap-2 text-[13px]">
  <span class="text-muted" aria-hidden="true">{checked ? t('on') : t('off')}</span>
  <input
    type="checkbox"
    role="switch"
    class="switch"
    aria-label={label}
    {checked}
    {disabled}
    onchange={(event) => {
      const wish = event.currentTarget.checked;
      event.currentTarget.checked = checked;
      onchange(wish);
    }}
  />
</label>
