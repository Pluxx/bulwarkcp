<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { refreshSession, session } from '#lib/session.svelte.ts';
  import CopyButton from '#lib/ui/CopyButton.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SecretOnce from '#lib/ui/SecretOnce.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { readQr } from './qr.ts';

  const t = messages('account.totp', {
    scan: 'Scan this code with your authenticator app.', qr: 'QR code for the authenticator app', manual: 'Or type this key into the app', copy: 'Copy key',
    code: 'Code shown by the app', none: 'Enter the 6 digits shown by the app.', submit: 'Verify and switch on',
    codes: 'Recovery codes', codesNote: 'Each works once if you lose your device. Keep them outside this computer; they are not shown again.',
    saved: 'I have stored the codes', done: 'Continue',
  });
  /** Links an authenticator app, then shows the recovery codes. `ondone` runs when they were acknowledged. */
  let { ondone }: { ondone: () => void } = $props();
  let setup = $state.raw<Schemas['TotpSetup']>();
  let codes = $state.raw<string[]>();
  let code = $state('');
  let stored = $state(false);
  const qr = $derived(setup && readQr(setup.qr_svg));

  const start = new Form(async () => {
    setup = await ok(api.POST('/account/totp/begin'));
  });
  onMount(() => void start.submit());
  let release = () => {};
  onDestroy(() => release());
  function finish() {
    codes = setup = undefined;
    release();
    ondone();
  }
  const form = new Form(async () => {
    const digits = code.replace(/\s/g, '');
    if (!form.check({ code: !/^\d{6}$/.test(digits) && t('none') })) return;
    const answer = await ok(api.POST('/account/totp/confirm', { body: { code: digits } }));
    release = session.stay();
    codes = answer.codes;
    await refreshSession(); // new session, new CSRF token
  }, ['code']);
</script>

{#if codes}
  <SecretOnce label={t('codes')} value={codes} note={t('codesNote')} file="bulwarkcp-recovery-codes.txt" />
  <label class="mt-4 flex min-h-6 items-center gap-2 text-[13px]"><input type="checkbox" class="checkbox" bind:checked={stored} />{t('saved')}</label>
  <button type="button" class="btn btn-primary mt-4" disabled={!stored} onclick={finish}>{t('done')}</button>
{:else if setup && qr}
  <form class="grid gap-4 sm:grid-cols-[11rem_1fr]" novalidate onsubmit={form.submit}>
    <svg viewBox="0 0 {qr.size} {qr.size}" class="size-44 max-sm:mx-auto" role="img" aria-label={t('qr')} shape-rendering="crispEdges">
      <path d="M0 0h{qr.size}v{qr.size}H0z" fill="#fff" /><path d={qr.path} fill="#000" />
    </svg>
    <div class="grid min-w-0 content-start gap-4">
      <p class="text-[13px]">{t('scan')}</p>
      <div>
        <p class="text-xs text-muted">{t('manual')}</p>
        <p class="flex items-center gap-1 font-mono text-[13px] break-all">{setup.secret.replace(/(.{4})(?=.)/g, '$1 ')}<CopyButton value={setup.secret} label={t('copy')} /></p>
      </div>
      <TextField label={t('code')} bind:value={code} mono inputmode="numeric" autocomplete="one-time-code" maxlength={7} required error={form.field('code')} />
      {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
      <div><SubmitButton label={t('submit')} busy={form.busy} /></div>
    </div>
  </form>
{:else if start.message}
  <Notice type="error">{start.message}</Notice>
{:else}
  <Skeleton class="h-44" />
{/if}
