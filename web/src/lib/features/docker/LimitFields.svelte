<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import TextField from '#lib/ui/TextField.svelte';
  import type { Limits } from './stack.ts';

  const t = messages('docker.limits', { title: 'Limits', help: 'The stack can never use more than this, so it cannot slow down the rest of the server.', memory: 'Memory in MB', memoryHelp: 'About 190 MB of it go to Docker itself.', minimum: 'At least {min} MB for this app.', cpu: 'Processor in %', cpuHelp: '100 is one core.', tasks: 'Processes' });
  let { limits = $bindable(), min, error, bare = false }: { limits: Limits; min?: number; error?: string; /** Something around it has the title already. */ bare?: boolean } = $props();
</script>

<fieldset>
  <legend class={bare ? 'sr-only' : 'text-[15px] font-semibold'}>{t('title')}</legend>
  <p class="help mb-3">{t('help')}</p>
  <div class="grid items-start gap-3 sm:grid-cols-3">
    <TextField label={t('memory')} help={min ? `${t('minimum', { min })} ${t('memoryHelp')}` : t('memoryHelp')} type="number" min={min ?? 256} max="262144" step="1" bind:value={limits.memory_mb} required {error} />
    <TextField label={t('cpu')} help={t('cpuHelp')} type="number" min="1" step="1" bind:value={limits.cpu_percent} required />
    <TextField label={t('tasks')} type="number" min="1" step="1" bind:value={limits.tasks} required />
  </div>
</fieldset>
