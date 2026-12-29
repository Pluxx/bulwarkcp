<script lang="ts">
  import { untrack } from 'svelte';
  import { consoleLine } from '#lib/features/sites/terminal/connection.ts';
  import TerminalPanel from '#lib/features/sites/terminal/TerminalPanel.svelte';
  import UploadList from '#lib/features/sites/files/UploadList.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import { attachmentsOf, takeFiles } from './attach.svelte.ts';
  import { asPaste } from './input.ts';
  import MessageBox from './MessageBox.svelte';
  import type { Console, Workspace } from './queries.ts';

  const t = messages('coding.terminal', { attach: 'Attach files' });
  type Props = { console: Console; workspace: Workspace; title: string; label: string; phase: 'opening' | 'open' | 'closed'; onclose: () => void };
  let { console, workspace, title, label, phase = $bindable(), onclose }: Props = $props();
  const line = $derived(consoleLine(console.id));
  let panel = $state<TerminalPanel>();
  let picker: HTMLInputElement;
  const attachments = attachmentsOf(untrack(() => console.id), untrack(() => workspace));
  $effect(() => {
    if (phase === 'open') return untrack(() => attachments.connect((text) => panel?.send(text)));
  });
  const take = takeFiles((files) => phase === 'open' && void attachments.add(files));
</script>

{#snippet tools()}
  <button type="button" class="btn btn-sm" disabled={phase !== 'open'} onclick={() => picker.click()}><Icon name="upload" /><span class="max-sm:sr-only">{t('attach')}</span></button>
{/snippet}

<input class="hidden" type="file" multiple aria-label={t('attach')} tabindex="-1" bind:this={picker} onchange={() => { void attachments.add([...(picker.files ?? [])]); picker.value = ''; }} />
<TerminalPanel bind:this={panel} bind:phase {title} {label} {line} programsCopy {tools} area={take} {onclose} />
<UploadList uploads={attachments.uploads} />
<MessageBox disabled={phase !== 'open'} onsend={(text) => panel?.submit((bracketed) => asPaste(text, bracketed))} />
