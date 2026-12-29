<script lang="ts">
  import { onMount } from 'svelte';
  import { attempt } from '#lib/attempt.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Notice from '#lib/ui/Notice.svelte';
  import Switch from '#lib/ui/Switch.svelte';
  import { canPush, endPush, pushIsOn, renewPush, startPush } from './push.ts';

  const t = messages('coding.push', {
    label: 'Notify me when an agent waits', waiting: 'Waits for you', help: 'Sent through the push service of your browser’s vendor, encrypted, and only to browsers where you turn it on. It ends when you sign out.',
    impossible: 'This needs a certificate that the browser trusts. On an iPhone or iPad, add the panel to the home screen first.',
    denied: 'The browser blocks notifications of this panel. Allow them in the site settings, next to the address, and turn this on again.',
  });
  const possible = canPush();
  let on = $state(false);
  let busy = $state(false);
  let denied = $state(false);

  onMount(() => {
    void pushIsOn().then(async (is) => {
      on = is;
      if (is) await renewPush(t('waiting'));
    }).catch(() => undefined);
  });
  /** Nothing is awaited before startPush: browsers ask for permission only right after a click. */
  async function change(wish: boolean) {
    busy = true;
    await attempt(async () => {
      if (wish) {
        on = await startPush(t('waiting'));
        denied = !on;
      } else {
        await endPush();
        on = false;
      }
    });
    busy = false;
  }
</script>

<div class="grid gap-1">
  <div class="flex flex-wrap items-center gap-2 text-[13px]">
    <span aria-hidden="true">{t('label')}</span>
    <Switch label={t('label')} checked={on} disabled={!possible || busy} onchange={change} />
  </div>
  <p class="text-xs text-muted">{possible ? t('help') : t('impossible')}</p>
  {#if denied}<Notice type="warning">{t('denied')}</Notice>{/if}
</div>
