<script lang="ts">
  import { allZones } from '#lib/zones.ts';
  import Field from './Field.svelte';

  type Props = { label: string; value: string; help?: string; error?: string; placeholder?: string; disabled?: boolean; required?: boolean; class?: string };
  /** A time zone such as Europe/Berlin: typing any part of its name suggests what fits. */
  let { label, value = $bindable(), help, error, placeholder, disabled, required, class: classes }: Props = $props();
  const id = $props.id();
</script>

<Field {label} {help} {error} {required} class={classes}>
  {#snippet children(control)}
    <input class="input" list="{id}-zones" maxlength="64" autocomplete="off" autocapitalize="off" spellcheck="false" {placeholder} {disabled} {...control} bind:value />
    <datalist id="{id}-zones">{#each allZones() as zone (zone)}<option value={zone}></option>{/each}</datalist>
  {/snippet}
</Field>
