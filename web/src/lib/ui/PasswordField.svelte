<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import Field from './Field.svelte';
  import Icon from './Icon.svelte';

  const t = messages('ui.password', { show: 'Show password' });
  type Props = { label: string; value: string; autocomplete: 'current-password' | 'new-password' | 'off'; name?: string; help?: string; error?: string; required?: boolean };
  let { label, value = $bindable(), autocomplete, name = 'password', help, error, required = true }: Props = $props();
  let shown = $state(false);
</script>

<Field {label} {help} {error} {required}>
  {#snippet children(control)}
    <div class="relative">
      <input class="input pe-10" type={shown ? 'text' : 'password'} {name} {autocomplete} spellcheck="false" autocapitalize="off" {...control} bind:value />
      <button type="button" class="btn btn-ghost btn-sm btn-icon absolute end-0.5 top-1/2 -translate-y-1/2" aria-label={t('show')} aria-pressed={shown} onclick={() => (shown = !shown)}>
        <Icon name={shown ? 'eye-off' : 'eye'} />
      </button>
    </div>
  {/snippet}
</Field>
