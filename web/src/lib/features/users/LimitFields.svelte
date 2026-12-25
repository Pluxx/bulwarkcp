<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import { feature } from '#lib/session.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { LIMIT_RANGES as RANGES, type LimitDraft } from './limits.ts';

  const t = messages('users.limits', {
    title: 'Limits', sites: 'Sites', sitesHelp: 'Those in the trash count too.', databases: 'Databases', storage: 'Storage (GB)', storageHelp: 'Files, databases and backups count together. 0 means no limit.',
    memory: 'Memory per site (MB)', cpu: 'Processor per site (%)', cpuHelp: '100 is one full core.', change: 'A new memory or processor limit also applies to the sites of the customer that have the old one.',
    shell: 'SSH access', shellHelp: 'The customer may add keys that open a shell in their own sites.', shellOff: 'Has no effect until SSH access is switched on under Settings, Features.',
  });
  /** `existing`: the customer may have sites already. */
  let { limits = $bindable(), existing, error }: { limits: LimitDraft; existing: boolean; error: (field: string) => string | undefined } = $props();
</script>

{#snippet amount(label: string, field: keyof typeof RANGES, help?: string)}
  <TextField {label} {help} type="number" step="1" inputmode="numeric" min={RANGES[field][0]} max={RANGES[field][1]} required bind:value={limits[field]} error={error(`customer.${field}`)} />
{/snippet}
<fieldset class="min-w-0">
  <legend class="label">{t('title')}</legend>
  <div class="grid items-start gap-3 sm:grid-cols-2">
    {@render amount(t('sites'), 'sites', t('sitesHelp'))}
    {@render amount(t('databases'), 'databases')}
    <TextField class="sm:col-span-2" label={t('storage')} help={t('storageHelp')} type="number" step="any" inputmode="decimal" min={0} required bind:value={limits.storage} error={error('customer.disk_mb')} />
    {@render amount(t('memory'), 'memory_mb')}
    {@render amount(t('cpu'), 'cpu_percent', t('cpuHelp'))}
    <div class="sm:col-span-2"><Checkbox label={t('shell')} help={feature('ssh') ? t('shellHelp') : `${t('shellHelp')} ${t('shellOff')}`} bind:checked={limits.shell} /></div>
  </div>
  {#if existing}<p class="help">{t('change')}</p>{/if}
  {#if error('customer')}<p class="mt-1 text-xs text-danger" role="alert">{error('customer')}</p>{/if}
</fieldset>
