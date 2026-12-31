<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import TextField from '#lib/ui/TextField.svelte';

  const t = messages('coding.helpers.model', {
    optional: 'Model (optional)', optionalHelp: 'As the agent itself calls it. Empty: the one it uses anyway.',
    model: 'Model', help: 'With its company, such as deepseek/deepseek-flash. This agent works with many companies, so it needs to know which one.',
  });
  let { value = $bindable(), needed, error }: { value: string; needed: boolean; error: string | undefined } = $props();
</script>

<TextField label={t(needed ? 'model' : 'optional')} help={t(needed ? 'help' : 'optionalHelp')} bind:value mono maxlength={100} autocomplete="off" autocapitalize="off" spellcheck={false} required={needed} {error} />
