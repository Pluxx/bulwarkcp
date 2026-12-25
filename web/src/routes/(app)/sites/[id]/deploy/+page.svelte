<script lang="ts">
  import Gate from '#lib/features/sites/Gate.svelte';
  import GitDeploy from '#lib/features/sites/GitDeploy.svelte';
</script>

<Gate needs="getGitDeploy"><GitDeploy /></Gate>
