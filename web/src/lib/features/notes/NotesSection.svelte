<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Section from '#lib/ui/Section.svelte';
  import { notesOptions, type Kind } from './notes.ts';
  import NotesDialog from './NotesDialog.svelte';
  import TagList from './TagList.svelte';

  const t = messages('notes.section', { title: 'Notes and tags', edit: 'Edit notes', none: 'No note yet.', siteReaders: 'Shared with everyone who can see this site.', stackReaders: 'Shared with everyone who can see this stack.' });
  let { kind, id, editable }: { kind: Kind; id: number; editable: boolean } = $props();
  const query = createQuery(() => notesOptions(kind, id));
  let editing = $state(false);
</script>

<Section title={t('title')}>
  {#snippet actions()}
    {#if editable && query.data}<button type="button" class="btn btn-sm" onclick={() => (editing = true)}><Icon name="pencil" />{t('edit')}</button>{/if}
  {/snippet}
  <Load {query} rows={2}>
    {#snippet children(notes)}
      <div class="grid gap-2 px-4 py-3 text-[13px]">
        {#if notes.note}<p class="break-words whitespace-pre-wrap">{notes.note}</p>{:else}<p class="text-muted">{t('none')}</p>{/if}
        <TagList tags={notes.tags} />
        <p class="text-xs text-muted">{t(kind === 'site' ? 'siteReaders' : 'stackReaders')}</p>
      </div>
      {#if editing}<NotesDialog {kind} {id} {notes} onclose={() => (editing = false)} />{/if}
    {/snippet}
  </Load>
</Section>
