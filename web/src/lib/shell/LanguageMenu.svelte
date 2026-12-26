<script lang="ts">
  import { currentLocale, messages } from '#lib/i18n/index.ts';
  import { chooseLanguage, LANGUAGES, type Language } from '#lib/i18n/languages.ts';
  import { session } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Menu from '#lib/ui/Menu.svelte';

  const t = messages('shell.language', { label: 'Language: {name}' });
  let { class: classes = 'btn btn-ghost btn-icon', named = false }: { class?: string; /** Shows the name beside the icon. */ named?: boolean } = $props();
  const current = $derived(LANGUAGES[currentLocale() as Language] ?? LANGUAGES.en);
  const items = $derived((Object.keys(LANGUAGES) as Language[]).filter((code) => code === 'en' || code === currentLocale() || session.info?.languages?.includes(code)).map((code) => ({ label: LANGUAGES[code], lang: code, checked: code === currentLocale(), run: () => chooseLanguage(code) })));
</script>

{#if items.length > 1}<Menu label={t('label', { name: current })} class={classes} {items}>{#snippet trigger()}<Icon name="languages" />{#if named}<span>{current}</span>{/if}{/snippet}</Menu>{/if}
