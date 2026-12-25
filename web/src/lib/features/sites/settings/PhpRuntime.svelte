<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { RANGES, useRuntime, type Runtime, type SettingsDraft } from './form.ts';

  interface Props {
    draft: SettingsDraft;
    /** The PHP version that comes with FrankenPHP; empty if the server doesn't have it. */
    franken: string;
    /** What PHP-FPM can run, best first. */
    versions: string[];
    error: (field: string) => string | undefined;
  }
  let { draft = $bindable(), franken, versions, error }: Props = $props();
  const t = messages('sites.phpRuntime', {
    title: 'What runs PHP', fpm: 'PHP-FPM (recommended)', fpmText: 'Works with everything and uses no memory while nobody visits.',
    frankenphp: 'FrankenPHP', frankenphpText: 'For Symfony or Laravel apps built for worker mode: the app stays loaded and answers faster. Uses about 50 MB of memory while it runs, PHP-FPM about 20 MB; large apps need more. Not for WordPress.',
    differences: 'Runs PHP {version} only. Files named .user.ini have no effect, and a crash interrupts all visitors of the site at once. After a few quiet minutes it stops and uses no memory, like PHP-FPM.',
    worker: 'Keep the app loaded', workerHelp: 'Called worker mode. The app has to support it. Changes to its files take effect after a deploy or a restart of the site, not when you upload them.',
    script: 'Worker script', scriptHelp: 'Inside the public folder: index.php for Symfony, frankenphp-worker.php for Laravel.',
    workers: 'Copies of the app', workersHelp: 'Each answers one request at a time and keeps its memory. At most as many as requests at the same time.',
    missing: 'FrankenPHP, which keeps Symfony and Laravel apps loaded, is not installed.', install: 'Open System, Components',
  });
  const runtime = $derived<Runtime>(draft.php.runtime ?? 'fpm');
  const CHOICES = [['fpm', 'fpmText'], ['frankenphp', 'frankenphpText']] as const;
  let before = '';
  function choose(next: Runtime) {
    if (next === 'frankenphp') before = draft.php_version;
    draft = useRuntime(draft, next, next === 'frankenphp' ? franken : before || versions[0] || '');
  }
</script>

{#if franken || runtime === 'frankenphp'}
  <fieldset class="grid gap-2">
    <legend class="label">{t('title')}</legend>
    <div class="grid gap-2 sm:grid-cols-2">
      {#each CHOICES as [id, text] (id)}
        <label class="choice">
          <input type="radio" class="checkbox mt-0.5" name="runtime" value={id} disabled={id === 'frankenphp' && !franken} checked={runtime === id} onchange={() => choose(id)} aria-describedby="runtime-{id}" />
          <span class="min-w-0 flex-1"><span class="block text-[13px] font-medium">{t(id)}</span><span id="runtime-{id}" class="help mt-0 block">{t(text)}</span></span>
        </label>
      {/each}
    </div>
    {#if error('php.runtime')}<p class="text-xs text-danger" role="alert">{error('php.runtime')}</p>{/if}
  </fieldset>
  {#if runtime === 'frankenphp'}
    <p class="text-xs text-muted">{t('differences', { version: draft.php_version })}</p>
    <Checkbox label={t('worker')} help={t('workerHelp')} bind:checked={() => draft.php.worker_script !== undefined, (on) => (draft.php = { ...draft.php, worker_script: on ? 'index.php' : undefined, workers: on ? Math.min(2, draft.php.max_children) : undefined })} />
    {#if draft.php.worker_script !== undefined}
      <div class="ms-6 grid max-w-2xl gap-4 sm:grid-cols-2">
        <TextField label={t('script')} help={t('scriptHelp')} bind:value={() => draft.php.worker_script ?? '', (value) => (draft.php.worker_script = String(value))} mono maxlength={500} autocomplete="off" autocapitalize="off" spellcheck={false} required error={error('php.worker_script')} />
        <TextField label={t('workers')} help={t('workersHelp')} type="number" step="1" min={RANGES['php.workers'][0]} max={RANGES['php.workers'][1]} inputmode="numeric" bind:value={() => draft.php.workers ?? 0, (value) => (draft.php.workers = value as number)} error={error('php.workers')} />
      </div>
    {/if}
  {/if}
{:else if allowed('installComponent')}
  <p class="text-xs text-muted">{t('missing')} <a class="link" href="/system/components">{t('install')}</a></p>
{/if}
