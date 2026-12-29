<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import { can, session } from '#lib/session.svelte.ts';
  import Notice from '#lib/ui/Notice.svelte';
  import { tip } from '#lib/ui/tip.ts';

  const t = messages('overview.factor', {
    text: 'Only your password protects this server. With a passkey or an app for codes, a stolen password is not enough to get in.', setUp: 'Set up a second factor', later: 'Not now', laterHint: 'Asks again in 30 days in this browser',
  });
  const PAUSE = 30 * 86_400_000;
  const KEY = `bcp.factor.${session.user?.id}`;
  let later = $state(read());
  const open = $derived(can('admin') && !!session.user && !session.user.totp && !session.user.passkeys && !later);

  function read(): boolean {
    try {
      return Date.now() - Number(localStorage.getItem(KEY)) < PAUSE;
    } catch {
      return false; // blocked storage: asks again after a reload
    }
  }
  function postpone() {
    later = true;
    document.querySelector<HTMLElement>('#main')?.focus(); // the button that was pressed is gone
    try {
      localStorage.setItem(KEY, String(Date.now()));
    } catch {
      // see above
    }
  }
</script>

{#if open}
  <Notice type="warning">
    <div class="flex flex-wrap items-center gap-x-4 gap-y-2">
      <p class="min-w-0 flex-1 basis-72">{t('text')}</p>
      <div class="flex gap-2"><a class="btn btn-sm" href="/account">{t('setUp')}</a><button type="button" class="btn btn-ghost btn-sm" {...tip(t('laterHint'))} onclick={postpone}>{t('later')}</button></div>
    </div>
  </Notice>
{/if}
