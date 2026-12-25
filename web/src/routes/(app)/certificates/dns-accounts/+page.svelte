<script lang="ts">
  import DnsAccounts from '#lib/features/certificates/DnsAccounts.svelte';
  import { allowed } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
</script>

{#if allowed('listDnsAccounts')}<DnsAccounts />{:else}<Forbidden />{/if}
