import { badName } from './paths.ts';

/** A file of a folder that is uploaded, with its place below the folder that is open. */
export type Picked = { file: File; path: string };
/** `folders` also holds empty ones; `skipped` are paths the server would refuse. */
export type Tree = { files: Picked[]; folders: string[]; skipped: string[] };

/** More than this goes better over SFTP or as a zip: every file is a request. */
export const MAX_FILES = 2000;
export class TooMany extends Error {}

const usable = (path: string) => path.length <= 1024 && path.split('/').every((part) => !badName(part) && new TextEncoder().encode(part).length <= 255);
const parentsOf = (path: string) => path.split('/').slice(0, -1).map((_, i, all) => all.slice(0, i + 1).join('/'));

function addFile(tree: Tree, file: File, path: string): void {
  if (!usable(path)) return void tree.skipped.push(path);
  if (tree.files.length >= MAX_FILES) throw new TooMany();
  tree.files.push({ file, path });
}
function addFolder(tree: Tree, path: string): void {
  if (!usable(path)) return void tree.skipped.push(path);
  if (tree.folders.length >= MAX_FILES) throw new TooMany();
  tree.folders.push(path);
}

/** From the folder picker, which names each file by its path and leaves out empty folders. */
export function pickedTree(files: readonly File[]): Tree {
  const tree: Tree = { files: [], folders: [], skipped: [] };
  const seen = new Set<string>();
  for (const file of files) {
    const path = file.webkitRelativePath || file.name;
    for (const folder of parentsOf(path)) if (!seen.has(folder)) seen.add(folder) && addFolder(tree, folder);
    addFile(tree, file, path);
  }
  return tree;
}

const fileOf = (entry: FileSystemFileEntry) => new Promise<File>((resolve, reject) => entry.file(resolve, reject));
const readSome = (reader: FileSystemDirectoryReader) => new Promise<FileSystemEntry[]>((resolve, reject) => reader.readEntries(resolve, reject));

async function walk(tree: Tree, entry: FileSystemEntry, path: string): Promise<void> {
  if (entry.isFile) return addFile(tree, await fileOf(entry as FileSystemFileEntry), path);
  addFolder(tree, path);
  const reader = (entry as FileSystemDirectoryEntry).createReader();
  // The reader hands out a part at a time, and an empty one at the end.
  for (let part = await readSome(reader); part.length; part = await readSome(reader)) for (const child of part) await walk(tree, child, `${path}/${child.name}`);
}

/** From dropped entries. They have to be taken from the event before anything is awaited. */
export async function droppedTree(entries: readonly FileSystemEntry[]): Promise<Tree> {
  const tree: Tree = { files: [], folders: [], skipped: [] };
  for (const entry of entries) await walk(tree, entry, entry.name);
  return tree;
}

/** The server creates parents itself, so only folders without a folder in them have to be asked for. */
export function leaves(folders: readonly string[]): string[] {
  const parents = new Set(folders.flatMap(parentsOf));
  return folders.filter((folder) => !parents.has(folder));
}
