<script lang="ts">
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Notice from '#lib/ui/Notice.svelte';
  import { PACKAGES } from './providers.ts';

  const t = messages('ai.module', {
    missing: 'An AI needs the LLM Module, an optional package of the panel. It isn’t installed.', unfit: 'The LLM Module doesn’t fit this version of the panel. Until it is updated, no AI answers.', broken: 'The LLM Module doesn’t work at the moment. Until it is installed again, no AI answers.',
    open: 'Open Components', ask: 'An owner can do this under System, Components.',
  });
  /** Why no AI can answer, and where to change that. Nothing while the module is ready. */
  let { state }: { state: Schemas['PackState'] } = $props();
</script>

{#if state !== 'ready'}
  <Notice type={state === 'missing' ? 'info' : 'warning'}>{t(state)} {#if allowed('installPack')}<a class="link" href={PACKAGES}>{t('open')}</a>{:else}{t('ask')}{/if}</Notice>
{/if}
