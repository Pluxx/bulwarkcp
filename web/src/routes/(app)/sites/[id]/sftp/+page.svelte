<script lang="ts">
  import Gate from '#lib/features/sites/Gate.svelte';
  import SftpKeys from '#lib/features/sites/SftpKeys.svelte';
</script>

<Gate needs="listSshKeys"><SftpKeys /></Gate>
