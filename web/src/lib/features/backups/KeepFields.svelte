<script lang="ts" module>
  import { planWords as t } from './words.ts';

  export type Keep = { keep_daily: number | null; keep_weekly: number | null; keep_monthly: number | null };
  const KEEP = [['keep_daily', 'daily', 1, 365], ['keep_weekly', 'weekly', 0, 520], ['keep_monthly', 'monthly', 0, 120]] as const;
  export const keepProblems = (values: Keep): Record<string, string> =>
    Object.fromEntries(KEEP.filter(([field, , min, max]) => !(Number.isInteger(values[field]) && values[field]! >= min && values[field]! <= max)).map(([field, , min, max]) => [field, t('range', { min, max })]));
</script>

<script lang="ts">
  import TextField from '#lib/ui/TextField.svelte';

  /** How many backups a schedule keeps. */
  let { values = $bindable(), error }: { values: Keep; error: (name: string) => string | undefined } = $props();
</script>

<fieldset>
  <legend class="label">{t('keep')}</legend>
  <div class="grid grid-cols-3 items-start gap-3">
    {#each KEEP as [field, label, min, max] (field)}<TextField label={t(label)} type="number" {min} {max} bind:value={values[field]} error={error(field)} />{/each}
  </div>
  <p class="help">{t('keepHelp')}</p>
</fieldset>
