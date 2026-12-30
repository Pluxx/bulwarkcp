<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import Select from '#lib/ui/Select.svelte';
  import { isReady, type Tool } from '../queries.ts';

  const t = messages('coding.board.agent', { label: 'Agent', missing: '{name} (not installed)' });
  let { value = $bindable(), tools, error }: { value: string; tools: Tool[]; error: string | undefined } = $props();
  const agents = $derived(tools.filter(({ builtin }) => !builtin).toSorted((a, b) => Number(isReady(b)) - Number(isReady(a))));
  /** Installed ones, and the one that was chosen before; all of them while there is none, because a task can be written before. */
  const offered = $derived(agents.some(isReady) ? agents.filter((tool) => isReady(tool) || tool.id === value) : agents);
</script>

<Select label={t('label')} bind:value options={offered.map((tool) => ({ value: tool.id, label: isReady(tool) ? tool.name : t('missing', { name: tool.name }) }))} {error} />
