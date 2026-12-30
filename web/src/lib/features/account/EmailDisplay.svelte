<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { refreshSession, session } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Section from '#lib/ui/Section.svelte';
  import Select from '#lib/ui/Select.svelte';

  const t = messages('account.emails', { title: 'Email addresses', text: 'The panel shows them shortened, such as ar***z@e***e.com. You can show whole ones in the account menu.', label: 'Hide them again after', minutes: '1 minute|{count} minutes', saved: 'Saved' });
  let minutes = $state(session.info?.email_minutes ?? 5);
  const options = Array.from({ length: 10 }, (_, i) => ({ value: i + 1, label: t('minutes', { count: i + 1 }) }));

  async function save() {
    if (await attempt(() => ok(api.PUT('/account/display', { body: { email_minutes: minutes } })))) {
      await refreshSession();
      toast(t('saved'), { type: 'success' });
    } else minutes = session.info?.email_minutes ?? 5;
  }
</script>

<Section title={t('title')} text={t('text')}>
  <div class="p-4"><Select label={t('label')} bind:value={minutes} {options} onchange={save} class="[&>select]:max-w-sm" /></div>
</Section>
