import type { MediaItem, PhotoAlbum, RootInfo } from '../types.ts';

/** "Day 2" comes before "Day 10", and case does not matter. */
export const compareNames = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' }).compare;

export interface Folder {
  key: string;
  name: string;
  /** What is shown before the name: the shared folder, if needed, and the parents. */
  parents: string[];
  folders: Folder[];
  /** Files directly in this folder. */
  items: MediaItem[];
  /** Files in this folder and everything below it. */
  total: number;
  /** Stands for the files that are in no folder at all. */
  loose: boolean;
}

export const parentPath = (relPath: string) => relPath.split('/').slice(0, -1);

type Source = Pick<MediaItem, 'nodeId' | 'rootId'>;
/** Names the shared folder something is stored in. */
export type RootName = (source: Source) => string;

/**
 * Names the shared folder a file belongs to. A paired device does not send the
 * names of its shared folders, except through photos at their top level.
 */
export function rootNamer(localId: string, roots: readonly RootInfo[], albums: readonly PhotoAlbum[]): RootName {
  const names = new Map<string, string>();
  for (const album of albums) {
    if (!album.relPath) names.set(JSON.stringify([album.nodeId ?? localId, album.rootId]), album.title);
  }
  for (const root of roots) names.set(JSON.stringify([localId, root.id]), root.name);
  return ({ nodeId, rootId }) => names.get(JSON.stringify([nodeId || localId, rootId])) ?? 'Shared folder';
}

/**
 * Arranges files into the folders they are stored in. The shared folder's name
 * is left out when there is only one, because it would be the same everywhere.
 */
export function buildFolders(items: readonly MediaItem[], rootName: RootName, showDevice: boolean): Folder[] {
  const roots = new Map<string, Folder>();
  const all = new Map<string, Folder>();
  const make = (key: string, name: string, parents: string[]): Folder => ({ key, name, parents, folders: [], items: [], total: 0, loose: false });
  for (const item of items) {
    const rootKey = JSON.stringify([item.nodeId, item.rootId]);
    let folder = roots.get(rootKey);
    if (!folder) {
      folder = make(rootKey, rootName(item), showDevice && item.nodeName ? [item.nodeName] : []);
      roots.set(rootKey, folder);
    }
    folder.total++;
    const path = parentPath(item.relPath);
    for (let depth = 1; depth <= path.length; depth++) {
      const key = JSON.stringify([item.nodeId, item.rootId, ...path.slice(0, depth)]);
      let next = all.get(key);
      if (!next) {
        next = make(key, path[depth - 1], path.slice(0, depth - 1));
        all.set(key, next);
        folder.folders.push(next);
      }
      next.total++;
      folder = next;
    }
    folder.items.push(item);
  }

  const several = roots.size > 1;
  const arrange = (folders: Folder[], source: string[]) => {
    folders.sort((a, b) => compareNames(a.name, b.name));
    for (const folder of folders) {
      folder.parents = [...source, ...folder.parents];
      arrange(folder.folders, source);
    }
  };
  return [...roots.values()]
    .sort((a, b) => compareNames([...a.parents, a.name].join('/'), [...b.parents, b.name].join('/')))
    .flatMap((root) => {
      const source = several ? [...root.parents, root.name] : root.parents;
      arrange(root.folders, source);
      if (!root.items.length) return root.folders;
      return [...root.folders, { ...root, key: `${root.key}*`, name: 'Not in a folder', parents: source, folders: [], total: root.items.length, loose: true }];
    });
}

/** Every folder, including those inside others. */
export function allFolders(folders: readonly Folder[]): Folder[] {
  return folders.flatMap((folder) => [folder, ...allFolders(folder.folders)]);
}

/** A picture for a folder: its own first file, or one from further down. */
export function coverOf(folder: Folder): MediaItem {
  return folder.items[0] ?? coverOf(folder.folders[0]);
}

export interface SortOrder<K extends string> {
  by: K;
  descending: boolean;
}

/** Sorts a copy. Rows that compare equal stay in name order. */
export function sortRows<K extends string, T extends { title: string } & Record<K, string | number>>(rows: readonly T[], { by, descending }: SortOrder<K>): T[] {
  const compare = (a: T, b: T) => {
    const [left, right] = [a[by], b[by]];
    const order = typeof left === 'number' && typeof right === 'number' ? left - right : compareNames(String(left), String(right));
    return (descending ? -order : order) || compareNames(a.title, b.title);
  };
  return [...rows].sort(compare);
}
