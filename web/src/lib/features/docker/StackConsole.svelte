<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import LogView from '#lib/ui/LogView.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { serviceNames, type Stack } from './stack.ts';

  const t = messages('docker.console', {
    output: 'Console output', command: 'Command', commandHelp: 'Runs once and shows its answer. Do not type passwords: the answer stays on this page.', commandHelpOwn: 'A program with its arguments, e.g. ls -la /data. There is no shell, so pipes and variables do not work.', service: 'Service', serviceHelp: 'As it is called in the Compose file.', send: 'Send', noCommand: 'Enter a command.', noService: 'Enter a service.',
    stopped: 'The stack is not running', stoppedText: 'Start it to use the console.', empty: 'No answer',
  });
  /** Kept for this visit only. */
  const MAX = 2000;
  let { stack }: { stack: Stack } = $props();
  const own = $derived(!stack.recipe);
  const services = $derived(serviceNames(stack));
  // svelte-ignore state_referenced_locally
  let service = $state(serviceNames(stack)[0] ?? '');
  let command = $state('');
  let lines = $state.raw<string[]>([]);
  let answer = $state('');
  const uid = $props.id();

  const form = new Form(async () => {
    const text = command.trim();
    if (!form.check({ command: !text && t('noCommand'), service: own && !service.trim() && t('noService') })) return;
    const result = await ok(api.POST('/stacks/{id}/console', { params: { path: { id: stack.id } }, body: { command: text, ...(own && { service: service.trim() }) } }));
    lines = [...lines, `> ${text}`, ...result.lines].slice(-MAX);
    answer = result.lines.slice(-5).join('\n') || t('empty');
    command = '';
  }, ['command', 'service']);
</script>

{#if stack.state !== 'active'}
  <div class="card"><EmptyState icon="terminal" title={t('stopped')} text={t('stoppedText')} /></div>
{:else}
  <LogView label={t('output')} {lines} toolbar={false} class="h-[45dvh]" />
  <p class="sr-only" role="status">{answer}</p>
  <form class="card flex flex-wrap items-start gap-3 p-3" novalidate onsubmit={form.submit}>
    {#if form.message}<div class="w-full"><Notice type="error">{form.message}</Notice></div>{/if}
    {#if own}
      <TextField class="w-full sm:w-44" label={t('service')} help={t('serviceHelp')} bind:value={service} list="{uid}-services" mono autocomplete="off" spellcheck={false} required error={form.field('service')} />
      <datalist id="{uid}-services">{#each services as name (name)}<option value={name}></option>{/each}</datalist>
    {/if}
    <TextField class="flex-1 basis-60" label={t('command')} help={own ? t('commandHelpOwn') : t('commandHelp')} bind:value={command} mono maxlength={1000} autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('command')} />
    <SubmitButton class="mt-[1.45rem] max-sm:mt-0" label={t('send')} busy={form.busy} />
  </form>
{/if}
