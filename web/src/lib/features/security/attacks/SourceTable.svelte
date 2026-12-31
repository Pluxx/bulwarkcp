<script lang="ts">
  import Flag from '#lib/features/firewall/Flag.svelte';
  import { number } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Section from '#lib/ui/Section.svelte';
  import { kindName, type Attacks } from './attacks.ts';

  const t = messages('security.attacks.sources', { title: 'Most active addresses', address: 'Address', what: 'What', attempts: 'Attempts' });
  let { sources }: { sources: Attacks['sources'] } = $props();
</script>

<Section title={t('title')}>
  <table class="table-grid" aria-label={t('title')}>
    <thead><tr><th scope="col">{t('address')}</th><th scope="col">{t('what')}</th><th scope="col" class="num">{t('attempts')}</th></tr></thead>
    <tbody>
      {#each sources as { address, code, kind, count } (`${kind} ${address}`)}
        <tr>
          <td><span class="flex items-center gap-2"><Flag {code} /><span class="font-mono text-xs break-all">{address}</span></span></td>
          <td>{kindName(kind)}</td>
          <td class="num">{number(count)}</td>
        </tr>
      {/each}
    </tbody>
  </table>
</Section>
