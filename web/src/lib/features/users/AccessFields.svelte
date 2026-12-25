<script lang="ts">
  import type { Role } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import LimitFields from './LimitFields.svelte';
  import type { LimitDraft } from './limits.ts';
  import { choosesSites, roleHelp, roleName, ROLES } from './roles.ts';
  import SitePicker from './SitePicker.svelte';

  const t = messages('users.access', { role: 'Role', sites: 'Sites', sitesHelp: 'Everything else stays hidden from this person.', given: 'Existing sites', givenHelp: 'Optional: customers create their own sites. Here you can give them some that exist already.' });
  /** Role in words and, where it matters, limits and sites. */
  let { role = $bindable(), sites = $bindable(), limits = $bindable(), existing = false, error }: { role: Role; sites: number[]; limits: LimitDraft; existing?: boolean; error: (field: string) => string | undefined } = $props();
  const id = $props.id();
</script>

<fieldset>
  <legend class="label">{t('role')}</legend>
  <div class="grid gap-2">
    {#each ROLES as value (value)}
      <label class="choice">
        <input type="radio" class="checkbox mt-0.5" name="{id}-role" {value} bind:group={role} />
        <span class="min-w-0"><span class="block text-[13px] font-semibold">{roleName(value)}</span><span class="block text-xs text-muted">{roleHelp(value)}</span></span>
      </label>
    {/each}
  </div>
</fieldset>
{#if role === 'customer'}<LimitFields bind:limits {existing} {error} />{/if}
{#if choosesSites(role)}<SitePicker label={role === 'customer' ? t('given') : t('sites')} help={role === 'customer' ? t('givenHelp') : t('sitesHelp')} idOf={(site) => site.id} bind:chosen={sites} error={error('site_ids')} />{/if}
