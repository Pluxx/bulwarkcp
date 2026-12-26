<script lang="ts">
  import MailSettings from '#lib/features/mail/MailSettings.svelte';
  import FeatureGate from '#lib/features/settings/FeatureGate.svelte';
  import { can } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
</script>

{#if can('admin')}<FeatureGate name="mail" icon="message"><MailSettings /></FeatureGate>{:else}<Forbidden />{/if}
