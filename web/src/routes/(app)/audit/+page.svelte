<script lang="ts">
  import AuditLog from '#lib/features/audit/AuditLog.svelte';
  import { allowed } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
</script>

{#if allowed('listAudit')}<AuditLog />{:else}<Forbidden />{/if}
