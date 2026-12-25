<script lang="ts">
  import Gate from '#lib/features/sites/Gate.svelte';
  import CronList from '#lib/features/sites/CronList.svelte';
</script>

<Gate needs="listCron"><CronList /></Gate>
