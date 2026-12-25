<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { dateTime } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Notice from '#lib/ui/Notice.svelte';
  import { systemOptions } from './queries.ts';

  const t = messages('system.restartNotice', {
    reboot: 'An update needs a restart of the server to take effect. Sites are offline for about a minute.', rebootHere: 'Use “Restart server” above, now or at night.', rebootOwner: 'An owner can do it on this page.',
    planned: 'The server restarts {time}.', cancel: 'Cancel the restart', canceled: 'The restart is cancelled',
  });
  /** On every page under System: the need for a restart usually shows after installing updates. */
  const query = createQuery(systemOptions);
  const system = $derived(query.data);
  const cancelReboot = () => attempt(async () => {
    await ok(api.DELETE('/system/reboot'));
    toast(t('canceled'), { type: 'success' });
    await queryClient.invalidateQueries({ queryKey: keys.system.info });
  });
</script>

{#if system?.reboot_at}<Notice type="warning">{t('planned', { time: dateTime(system.reboot_at) })}{#if allowed('cancelReboot')}{' '}<button type="button" class="link" onclick={cancelReboot}>{t('cancel')}</button>{/if}</Notice>
{:else if system?.reboot_required}<Notice type="warning">{t('reboot')} {allowed('scheduleReboot') ? t('rebootHere') : t('rebootOwner')}</Notice>{/if}
