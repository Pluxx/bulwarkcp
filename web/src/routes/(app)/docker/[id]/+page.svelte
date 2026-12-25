<script lang="ts">
  import { page } from '$app/state';
  import StackPage from '#lib/features/docker/StackPage.svelte';
</script>

{#key page.params.id}<StackPage id={Number(page.params.id)} />{/key}
