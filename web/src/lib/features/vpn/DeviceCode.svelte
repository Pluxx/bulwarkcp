<script lang="ts">
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { saveText } from '#lib/save.ts';
  import CopyButton from '#lib/ui/CopyButton.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import QrCode from '#lib/ui/QrCode.svelte';
  import { fileName } from './vpn.ts';

  const t = messages('vpn.code', {
    once: 'This is shown only once and holds the key of this one device. Show it to nobody, and add every other device by itself.',
    qr: 'QR code with the settings for the WireGuard app', install: 'Install the app “WireGuard” on the device, from its app store or from', newTab: '(opens in a new tab)',
    scan: 'Tap + in the app and scan this code. Any name will do, and the device may ask whether the app is allowed to add a VPN.', on: 'Switch the new tunnel on. This page then says that it is connected.',
    file: 'A computer, or the device you are holding?', fileText: 'Download the file instead, and import it in the WireGuard app. Then delete it, because it holds the key.', download: 'Download file', copy: 'Copy settings',
  });
  let { secret, endpoint, ontaken }: { secret: Pick<Schemas['VpnDeviceAdded'], 'config' | 'qr_svg'>; endpoint: string; ontaken: () => void } = $props();

  function download() {
    saveText(fileName(endpoint), secret.config, 'application/octet-stream'); // some phones add ".txt" to a text
    ontaken();
  }
</script>

<Notice type="warning">{t('once')}</Notice>
<div class="grid gap-5 sm:grid-cols-[22rem_minmax(0,1fr)]">
  <QrCode svg={secret.qr_svg} label={t('qr')} class="w-full max-w-88 rounded-md border border-border max-sm:mx-auto" />
  <div class="grid content-start gap-4 text-[13px]">
    <ol class="grid list-decimal gap-2 ps-5">
      <li>{t('install')} <a class="link" href="https://www.wireguard.com/install/" target="_blank" rel="noopener noreferrer">wireguard.com<Icon name="external-link" class="ms-1 inline size-3.5" /><span class="sr-only">{` ${t('newTab')}`}</span></a></li>
      <li>{t('scan')}</li>
      <li>{t('on')}</li>
    </ol>
    <section class="border-t border-border pt-3">
      <h3 class="font-medium">{t('file')}</h3>
      <p class="text-muted">{t('fileText')}</p>
      <div class="mt-2 flex flex-wrap gap-2">
        <button type="button" class="btn btn-sm" onclick={download}><Icon name="download" />{t('download')}</button>
        <CopyButton value={secret.config} label={t('copy')} text oncopied={ontaken} />
      </div>
    </section>
  </div>
</div>
