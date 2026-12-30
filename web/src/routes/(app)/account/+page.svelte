<script lang="ts">
  import EmailDisplay from '#lib/features/account/EmailDisplay.svelte';
  import Notifications from '#lib/features/account/Notifications.svelte';
  import SecuritySettings from '#lib/features/account/SecuritySettings.svelte';
  import { allowed } from '#lib/session.svelte.ts';
</script>

<div class="grid max-w-3xl gap-4"><SecuritySettings /><EmailDisplay />{#if allowed('subscribePush')}<Notifications />{/if}</div>
