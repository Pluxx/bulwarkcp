<script lang="ts">
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Section from '#lib/ui/Section.svelte';
  import Switch from '#lib/ui/Switch.svelte';
  import { saveSettings, type Settings } from './queries.ts';

  const t = messages('settings.confirm', {
    title: 'Confirm risky actions', on: 'Before risky actions such as deleting a site, the panel asks again for the authenticator or passkey, or for the password of an account without them, when the last confirmation is older than 10 minutes.',
    off: 'Signing in is enough: anybody at an open browser can do everything you can.', always: 'Changes to sign-in data and accounts always ask.',
    offTitle: 'Stop confirming risky actions?', offBody: 'Signing in is then enough for everybody who uses this panel. Anybody at an open browser can delete sites and databases without another confirmation.', offAction: 'Stop confirming', saved: 'Setting saved',
  });
  let { settings }: { settings: Settings } = $props();
  const on = $derived(settings.confirm_actions ?? true);
  let saving = $state(false);

  async function change(next: boolean) {
    if (!next && !(await confirmAction({ title: t('offTitle'), body: t('offBody'), action: t('offAction'), danger: true }))) return;
    saving = true;
    if (await attempt(() => saveSettings({ confirm_actions: next }))) toast(t('saved'), { type: 'success' });
    saving = false;
  }
</script>

<Section title={t('title')}>
  {#snippet actions()}<Switch label={t('title')} checked={on} disabled={saving || !allowed('updateSettings')} onchange={change} />{/snippet}
  <p class="px-4 pb-4 text-[13px] text-muted">{on ? t('on') : t('off')} {t('always')}</p>
</Section>
