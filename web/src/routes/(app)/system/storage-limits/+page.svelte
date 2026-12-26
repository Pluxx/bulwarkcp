<script lang="ts">
  import QuotaUse from '#lib/features/system/QuotaUse.svelte';
  import FeatureGate from '#lib/features/settings/FeatureGate.svelte';
  import { can } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
</script>

{#if can('admin')}<FeatureGate name="quota" icon="hard-drive"><QuotaUse /></FeatureGate>{:else}<Forbidden />{/if}
