<script lang="ts" module>
  export type EnvRow = { name: string; value: string; /** Set on the server: an empty value keeps the stored one. */ stored: boolean };
</script>

<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';

  const t = messages('docker.env', { title: 'Variables', help: 'Use them in the Compose file as $' + '{NAME}. Values are stored encrypted.', name: 'Name of variable {n}', value: 'Value of variable {n}', valueOf: 'Value of {name}', namePlaceholder: 'NAME', valuePlaceholder: 'Value', keep: 'Stored. Type to replace it', add: 'Add variable', remove: 'Remove variable {n}' });
  let { env = $bindable(), error, title = t('title'), help = t('help') }: { env: EnvRow[]; error?: string; title?: string; help?: string } = $props();
</script>

<fieldset>
  <legend class="text-[15px] font-semibold">{title}</legend>
  <p class="help mb-2">{help}</p>
  {#if error}<p class="mb-2 flex items-start gap-1 text-xs text-danger" role="alert"><Icon name="circle-alert" class="mt-px size-3.5" />{error}</p>{/if}
  <ul class="grid gap-2">
    {#each env as row, i (row)}
      <li class="flex gap-2">
        <input class="input font-mono" aria-label={t('name', { n: i + 1 })} placeholder={t('namePlaceholder')} readonly={row.stored} maxlength="128" autocomplete="off" autocapitalize="off" spellcheck="false" bind:value={row.name} />
        <input class="input font-mono" aria-label={row.name ? t('valueOf', { name: row.name }) : t('value', { n: i + 1 })} placeholder={row.stored ? t('keep') : t('valuePlaceholder')} autocomplete="off" autocapitalize="off" spellcheck="false" bind:value={row.value} />
        <button type="button" class="btn btn-ghost btn-icon shrink-0" aria-label={t('remove', { n: i + 1 })} title={t('remove', { n: i + 1 })} onclick={() => (env = env.filter((item) => item !== row))}><Icon name="trash" /></button>
      </li>
    {/each}
  </ul>
  <button type="button" class="btn btn-sm {env.length ? 'mt-2' : ''}" onclick={() => (env = [...env, { name: '', value: '', stored: false }])}><Icon name="plus" />{t('add')}</button>
</fieldset>
