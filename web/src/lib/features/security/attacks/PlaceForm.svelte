<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { LIMITS } from './map.ts';
  import type { Place } from './world.ts';

  const t = messages('security.attacks.place', {
    how: 'Click on the map where the server stands, or type its coordinates.', unknown: 'The panel could not find out where this server stands.', help: 'Your hosting company can tell you where the data centre is. The place stays on this server.',
    lat: 'Latitude', lon: 'Longitude', range: 'Enter a number from {from} to {to}.', save: 'Save place', cancel: 'Cancel', saved: 'The place of the server is saved',
  });
  type Draft = { lat: number | null | undefined; lon: number | null | undefined };
  let { id, draft = $bindable(), unknown, onsaved, oncancel }: { id: string; draft: Draft; /** Nobody has set it, and the panel doesn't know the country. */ unknown: boolean; onsaved: (place: Place) => void; oncancel: () => void } = $props();

  function problem(name: keyof Draft): string | false {
    const [from, to] = LIMITS[name];
    const value = draft[name];
    return (value == null || value < from || value > to) && t('range', { from, to });
  }
  const form = new Form(async () => {
    if (!form.check({ lat: problem('lat'), lon: problem('lon') })) return;
    const place = { lat: draft.lat!, lon: draft.lon! };
    await ok(api.PUT('/security/attacks/place', { body: place }));
    toast(t('saved'), { type: 'success' });
    onsaved(place);
  }, ['lat', 'lon']);
</script>

<form {id} class="grid gap-3 border-t border-border px-4 py-3" novalidate onsubmit={form.submit}>
  <div class="flex flex-wrap items-start gap-x-4 gap-y-3">
    <div class="min-w-0 flex-1 basis-72 text-[13px]">
      <p class="font-medium">{#if unknown}{t('unknown')}{' '}{/if}{t('how')}</p>
      <p class="text-muted">{t('help')}</p>
    </div>
    <div class="flex flex-wrap items-start gap-3">
      <TextField class="w-32" label={t('lat')} type="number" step="any" min={LIMITS.lat[0]} max={LIMITS.lat[1]} required bind:value={draft.lat} error={form.field('lat')} />
      <TextField class="w-32" label={t('lon')} type="number" step="any" min={LIMITS.lon[0]} max={LIMITS.lon[1]} required bind:value={draft.lon} error={form.field('lon')} />
    </div>
  </div>
  {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
  <div class="flex flex-wrap gap-2"><SubmitButton label={t('save')} busy={form.busy} /><button type="button" class="btn" onclick={oncancel}>{t('cancel')}</button></div>
</form>
