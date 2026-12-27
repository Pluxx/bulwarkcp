<script lang="ts">
  import FeatureGate from '#lib/features/settings/FeatureGate.svelte';
  import Gate from '#lib/features/sites/Gate.svelte';
  import SlowPages from '#lib/features/sites/traffic/SlowPages.svelte';
  import SiteRequests from '#lib/features/sites/traffic/SiteRequests.svelte';
  import { openSite } from '#lib/features/sites/site.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Section from '#lib/ui/Section.svelte';

  const t = messages('sites.slow', { title: 'Slowest pages', text: 'Which paths took longest, read from the log when you open this' });
  const open = openSite();
</script>

<FeatureGate name="traffic" icon="chart"><Gate needs="getSiteRequests"><SiteRequests /></Gate></FeatureGate>
{#if allowed('getSlowPages')}<Section folded title={t('title')} text={t('text')}><SlowPages id={open().id} /></Section>{/if}
