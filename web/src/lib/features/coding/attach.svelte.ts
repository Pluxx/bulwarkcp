import type { Attachment } from 'svelte/attachments';
import { attempt } from '#lib/attempt.ts';
import { folderKey } from '#lib/features/sites/files/folders.ts';
import { workspaceFiles, type FileSource } from '#lib/features/sites/files/source.ts';
import { Uploads } from '#lib/features/sites/files/uploads.svelte.ts';
import { queryClient } from '#lib/query.ts';
import { safeName } from './input.ts';
import type { Workspace } from './queries.ts';

const FOLDER = 'uploads';

/** Files for a console: they are uploaded to the workspace, and their paths are typed for the program to read. */
export class Attachments {
  readonly uploads: Uploads;
  readonly #source: FileSource;
  #type: ((text: string) => void) | undefined;
  /** Paths of files that arrived while no terminal was there. */
  #waiting = '';

  constructor({ id, name }: Workspace) {
    this.#source = workspaceFiles(id);
    this.uploads = new Uploads(this.#source, (folder, upload) => {
      const typed = `/srv/agents/${name}/work/${folder}/${upload.name} `;
      if (this.#type) this.#type(typed);
      else this.#waiting += typed;
      void queryClient.invalidateQueries({ queryKey: folderKey(this.#source, folder) });
    });
  }

  /** An open terminal takes the paths from now on. Returns the end of that. */
  connect(type: (text: string) => void): () => void {
    this.#type = type;
    if (this.#waiting) type(this.#waiting);
    this.#waiting = '';
    return () => (this.#type = undefined);
  }

  async add(files: readonly File[]): Promise<void> {
    if (!files.length) return;
    const safe = files.map((file) => new File([file], safeName(file.name, Math.random().toString(36).slice(2, 8)), { type: file.type }));
    await attempt(async () => {
      await this.#source.makeFolder({ path: FOLDER });
      this.uploads.add(safe, FOLDER);
    });
  }
}

/** Kept while the app runs, so that an upload goes on when its console is left. */
const kept = new Map<number, Attachments>();
export function attachmentsOf(console: number, workspace: Workspace): Attachments {
  return kept.get(console) ?? kept.set(console, new Attachments(workspace)).get(console)!;
}
// Only closing or reloading the tab stops an upload, so the browser asks first.
globalThis.addEventListener?.('beforeunload', (event) => {
  if ([...kept.values()].some(({ uploads }) => uploads.active)) event.preventDefault();
});

/** Takes files dropped on the area and images pasted into it. Text is pasted as before. */
export function takeFiles(take: (files: File[]) => void): Attachment<HTMLElement> {
  const over = (event: DragEvent) => event.dataTransfer?.types.includes('Files') && event.preventDefault();
  function drop(event: DragEvent) {
    if (!event.dataTransfer?.types.includes('Files')) return;
    event.preventDefault();
    take([...event.dataTransfer.files]);
  }
  function paste(event: ClipboardEvent) {
    const data = event.clipboardData;
    const images = [...(data?.files ?? [])].filter((file) => file.type.startsWith('image/'));
    if (!images.length || data?.getData('text/plain')) return;
    event.preventDefault();
    event.stopPropagation(); // the terminal would paste nothing
    take(images);
  }
  return (area) => {
    area.addEventListener('dragover', over);
    area.addEventListener('drop', drop);
    area.addEventListener('paste', paste, true);
    return () => {
      area.removeEventListener('dragover', over);
      area.removeEventListener('drop', drop);
      area.removeEventListener('paste', paste, true);
    };
  };
}
