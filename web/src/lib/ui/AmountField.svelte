<script lang="ts">
  import Field from './Field.svelte';

  type Props = {
    label: string;
    /** In the smallest unit; undefined when empty. */
    value: number | undefined;
    /** Smallest first. */
    units: { size: number; label: string }[];
    unitLabel: string;
    help?: string; error?: string; class?: string;
  };
  /** A number with a unit to choose, such as "2 days". */
  let { label, value = $bindable(), units, unitLabel, help, error, class: classes }: Props = $props();
  // svelte-ignore state_referenced_locally
  let size = $state((value ? units.findLast((unit) => value! % unit.size === 0) : units[1])?.size ?? units[0]!.size);
  // svelte-ignore state_referenced_locally
  let amount = $state<number | null>(value ? value / size : null);
  const take = () => (value = amount === null ? undefined : Math.round(amount * size));
</script>

<Field {label} {help} {error} class={classes}>
  {#snippet children(control)}
    <div class="flex gap-2">
      <input class="input min-w-0 flex-1" type="number" min="0" step="any" inputmode="decimal" {...control} bind:value={amount} oninput={take} />
      <select class="select w-auto" aria-label={unitLabel} bind:value={size} onchange={take}>{#each units as unit (unit.size)}<option value={unit.size}>{unit.label}</option>{/each}</select>
    </div>
  {/snippet}
</Field>
