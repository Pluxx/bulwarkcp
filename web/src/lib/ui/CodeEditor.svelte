<script lang="ts" module>
  import type { Language } from './codemirror.ts';
  export type { Language };
</script>

<script lang="ts">
  import { onMount } from 'svelte';
  import type { EditorHandle } from './codemirror.ts';
  import Skeleton from './Skeleton.svelte';

  type Props = { label: string; value: string; language?: Language; readonly?: boolean; class?: string; onsave?: () => void };
  /** Text editor with line numbers, search (Ctrl+F) and highlighting. The editor itself loads on first use. */
  let { label, value = $bindable(), language = 'text', readonly = false, class: classes = 'h-80', onsave }: Props = $props();
  let host: HTMLElement;
  let editor = $state.raw<EditorHandle>();

  onMount(() => {
    let gone = false;
    void import('./codemirror.ts').then(({ createEditor }) => {
      if (gone) return;
      editor = createEditor(host, { label, value, readonly, onchange: (text) => (value = text), onsave: () => onsave?.() });
    });
    return () => {
      gone = true;
      editor?.destroy();
    };
  });
  $effect(() => editor?.setValue(value));
  $effect(() => editor?.setLanguage(language));
  $effect(() => editor?.setReadonly(readonly));
</script>

<div class="card relative border-border-strong focus-within:outline-2 focus-within:-outline-offset-1 focus-within:outline-focus {classes}">
  {#if !editor}<div class="p-3"><Skeleton class="h-40" /></div>{/if}
  <div bind:this={host} class="h-full {editor ? '' : 'hidden'}"></div>
</div>
