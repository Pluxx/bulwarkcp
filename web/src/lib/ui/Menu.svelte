<script lang="ts" module>
  import type { IconName } from './icons.ts';

  export type MenuItem = {
    label: string;
    icon?: IconName;
    hint?: string;
    /** Language of the label, if it is another one. */
    lang?: string;
    /** A link instead of an action. */
    href?: string;
    run?: () => void;
    danger?: boolean;
    disabled?: boolean;
    checked?: boolean;
    /** `checked` is a switch of its own, not one choice of several. */
    toggle?: boolean;
    /** Rule above this item. */
    separated?: boolean;
  };
</script>

<script lang="ts">
  import type { Snippet } from 'svelte';
  import { Floating } from './floating.svelte.ts';
  import Icon from './Icon.svelte';

  type Props = { label: string; items: MenuItem[]; class?: string; align?: 'start' | 'end'; trigger?: Snippet; header?: Snippet };
  /** Button with a menu of actions; without `trigger` it is the "…" button of a row. */
  let { label, items, class: classes = 'btn btn-ghost btn-sm btn-icon', align = 'end', trigger, header }: Props = $props();
  const id = $props.id();
  const floating = new Floating(() => align);

  const entries = () => [...floating.panel.querySelectorAll<HTMLElement>('[data-item]')];
  function onkeydown(event: KeyboardEvent) {
    const list = entries();
    const at = list.indexOf(document.activeElement as HTMLElement);
    let to = { ArrowDown: at + 1, ArrowUp: at - 1, Home: 0, End: list.length - 1 }[event.key];
    if (to === undefined && event.key.length === 1 && event.key !== ' ') {
      const from = [...list.slice(at + 1), ...list.slice(0, at + 1)];
      to = list.indexOf(from.find((item) => item.textContent!.trim().toLowerCase().startsWith(event.key.toLowerCase()))!);
      if (to < 0) return;
    }
    if (event.key === 'Tab') floating.panel.hidePopover();
    if (to === undefined) return;
    event.preventDefault();
    list[(to + list.length) % list.length]?.focus();
  }
  function select(item: MenuItem) {
    if (item.disabled) return;
    // Closing first returns the focus to the button, where a dialog then finds it.
    floating.panel.hidePopover();
    floating.button.focus();
    item.run?.();
  }
</script>

{#snippet content(item: MenuItem)}
  {#if item.icon}<Icon name={item.icon} />{/if}
  <span class="min-w-0 flex-1 truncate" lang={item.lang}>{item.label}</span>
  {#if item.hint}<span class="text-xs text-subtle">{item.hint}</span>{/if}
  {#if item.checked}<Icon name="check" />{/if}
{/snippet}

<button bind:this={floating.button} type="button" class={classes} popovertarget={id} aria-haspopup="menu" aria-expanded={floating.open} aria-label={label} data-tip={label}>
  {#if trigger}{@render trigger()}{:else}<Icon name="ellipsis" />{/if}
</button>
<div
  {id}
  bind:this={floating.panel}
  aria-hidden={floating.filled && !floating.open ? 'true' : undefined}
  popover="auto"
  class="popover menu min-w-44 overflow-auto"
  ontoggle={(event) => {
    floating.toggle(event);
    if (floating.open) entries()[0]?.focus();
  }}
>
  {#if floating.filled}
    {@render header?.()}
    <div role="menu" tabindex="-1" aria-label={label} class="py-1" {onkeydown}>
      {#each items as item (item.label)}
        {#if item.separated}<div role="separator" class="my-1 border-t border-border"></div>{/if}
        {#if item.href}
          <a data-item role="menuitem" tabindex="-1" class="menu-item" href={item.href} onclick={() => floating.panel.hidePopover()}>{@render content(item)}</a>
        {:else}
          <button
            data-item
            type="button"
            role={item.checked === undefined ? 'menuitem' : item.toggle ? 'menuitemcheckbox' : 'menuitemradio'}
            aria-checked={item.checked}
            aria-disabled={item.disabled || undefined}
            tabindex="-1"
            class="menu-item {item.danger ? 'is-danger' : ''}"
            onclick={() => select(item)}>{@render content(item)}</button
          >
        {/if}
      {/each}
    </div>
  {/if}
</div>
