<script lang="ts">
  import { number, period } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { serverZone } from '#lib/serverZone.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Section from '#lib/ui/Section.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import ZoneField from '#lib/ui/ZoneField.svelte';
  import { RANGES, type SettingsDraft } from './form.ts';

  /** Of PHP itself. */
  const FIELDS = 1000;
  const SESSION = 24;
  const t = messages('sites.phpMore', {
    title: 'More for PHP', defaults: 'Time zone, form fields, sessions and OPcache. All as PHP has them', set: 'Changed: {names}', zone: 'Time zone', zoneHelp: 'Empty is that of the server. Type a part of the name, such as Berlin.', zoneServer: 'Empty is that of the server, {zone}. Type a part of the name, such as Berlin.',
    fields: 'Fields a form may have', fieldsHelp: 'Empty is the default of PHP, {count}. Large menus and page builders need more.', session: 'Keep sessions for (minutes)', sessionHelp: 'How long somebody stays signed in without opening a page. Empty is the default of PHP, {time}. An app may have its own time.',
    opcache: 'OPcache', opcacheHelp: 'Keeps compiled code in memory, which makes nearly every site faster. On is the default. Off only for finding an error.',
  });
  let { php = $bindable(), error }: { php: SettingsDraft['php']; error: (field: string) => string | undefined } = $props();
  const server = serverZone();
  const changed = $derived([php.timezone?.trim() && t('zone'), php.max_input_vars && t('fields'), php.session_minutes && t('session'), php.opcache === false && t('opcache')].filter(Boolean).join(', '));
  const wrong = $derived(['timezone', 'max_input_vars', 'session_minutes', 'opcache'].some((name) => error(`php.${name}`)));
</script>

{#snippet amount(name: 'max_input_vars' | 'session_minutes', label: string, help: string, usual: number)}
  <TextField {label} {help} type="number" step="1" min={0} max={RANGES[`php.${name}`][1]} inputmode="numeric" placeholder={String(usual)} bind:value={() => php[name] || null, (value) => (php[name] = (value as number | null) ?? 0)} error={error(`php.${name}`)} />
{/snippet}

<Section folded reveal={wrong} title={t('title')} text={changed ? t('set', { names: changed }) : t('defaults')}>
  <div class="grid gap-4 p-4">
    <ZoneField label={t('zone')} help={server.current ? t('zoneServer', { zone: server.current }) : t('zoneHelp')} class="max-w-md" bind:value={() => php.timezone ?? '', (value) => (php.timezone = value)} error={error('php.timezone')} />
    <div class="grid items-start gap-4 sm:grid-cols-2">
      {@render amount('max_input_vars', t('fields'), t('fieldsHelp', { count: number(FIELDS) }), FIELDS)}
      {@render amount('session_minutes', t('session'), t('sessionHelp', { time: period(SESSION * 60) }), SESSION)}
    </div>
    <div>
      <Checkbox label={t('opcache')} help={t('opcacheHelp')} bind:checked={() => php.opcache !== false, (on) => (php.opcache = on)} />
      {#if error('php.opcache')}<p class="mt-1 text-xs text-danger" role="alert">{error('php.opcache')}</p>{/if}
    </div>
  </div>
</Section>
