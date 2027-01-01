// Remembers unfinished uploads in this browser, so that they survive a reload.
// Everything here is best effort: without storage, uploads work until the page
// is closed.

/** Larger files are remembered without a copy, to spare the device's storage. */
export const MAX_COPY_BYTES = 50 * 1024 * 1024;
/** Unfinished uploads this old have been abandoned. */
const KEEP_MS = 30 * 24 * 60 * 60 * 1000;

export interface StoredUpload {
  id: string;
  node: string;
  owner: string;
  added: number;
  name: string;
  size: number;
  modified: number;
  subdir: string;
  state: 'unfinished' | 'failed' | 'cancelled';
  error?: string;
}

export interface RestoredUpload extends StoredUpload {
  file?: Blob;
}

export interface UploadStore {
  restore(node: string): Promise<RestoredUpload[]>;
  save(records: Omit<StoredUpload, 'owner'>[]): Promise<void>;
  copyFile(id: string, file: Blob): Promise<void>;
  remove(ids: string[]): Promise<void>;
  /** Removes everything, whichever tab or host it belongs to. */
  clear(): Promise<void>;
  /** False when another tab has taken the upload over. */
  owns(id: string): Promise<boolean>;
}

const ITEMS = 'items';
const FILES = 'files';
const TAB_REPLY_MS = 300;

function settled(tx: IDBTransaction): Promise<void> {
  return new Promise((resolve, reject) => {
    tx.oncomplete = () => resolve();
    tx.onabort = () => reject(tx.error);
    tx.onerror = () => reject(tx.error);
  });
}

function result<T>(request: IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => {
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error);
  });
}

/** An ID that is unique enough. crypto.randomUUID needs HTTPS. */
export function newId(): string {
  return Array.from(crypto.getRandomValues(new Uint32Array(4)), (n) => n.toString(36)).join('-');
}

export const abandoned = (record: Pick<StoredUpload, 'added'>, now = Date.now()) => now - record.added > KEEP_MS;

export function createUploadStore(): UploadStore {
  const owner = newId();
  let database: Promise<IDBDatabase> | undefined;
  const open = () => database ??= new Promise((resolve, reject) => {
    const request = indexedDB.open('relay-uploads', 1);
    request.onupgradeneeded = () => {
      request.result.createObjectStore(ITEMS, { keyPath: 'id' });
      request.result.createObjectStore(FILES);
    };
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error);
  });

  // Tabs answer for the uploads they are handling, so a second tab leaves them
  // alone. A tab the phone has frozen cannot answer; it finds out through owns.
  const channel = typeof BroadcastChannel === 'undefined' ? null : new BroadcastChannel('relay-uploads');
  let replies: Set<string> | null = null;
  channel?.addEventListener('message', ({ data }) => {
    if (data === 'who') channel.postMessage({ owner });
    else if (typeof data?.owner === 'string') replies?.add(data.owner);
  });
  const liveOwners = async () => {
    replies = new Set();
    channel?.postMessage('who');
    await new Promise((resolve) => setTimeout(resolve, TAB_REPLY_MS));
    const live = replies;
    replies = null;
    return live;
  };

  return {
    async restore(node) {
      const db = await open();
      const live = await liveOwners();
      const tx = db.transaction([ITEMS, FILES], 'readwrite');
      const done = settled(tx);
      const items = tx.objectStore(ITEMS);
      const records = await result(items.getAll() as IDBRequest<StoredUpload[]>);
      const free = records.filter((record) => record.owner !== owner && !live.has(record.owner));
      for (const { id } of free.filter((record) => abandoned(record))) {
        items.delete(id);
        tx.objectStore(FILES).delete(id);
      }
      const mine = free.filter((record) => record.node === node && !abandoned(record));
      const files = mine.map((record) => {
        items.put({ ...record, owner });
        return result(tx.objectStore(FILES).get(record.id) as IDBRequest<Blob | undefined>);
      });
      const blobs = await Promise.all(files);
      await done;
      return mine.map((record, i) => ({ ...record, file: blobs[i] })).sort((a, b) => a.added - b.added);
    },

    async save(records) {
      const tx = (await open()).transaction(ITEMS, 'readwrite');
      for (const record of records) tx.objectStore(ITEMS).put({ ...record, owner });
      await settled(tx);
    },

    async copyFile(id, file) {
      const tx = (await open()).transaction([ITEMS, FILES], 'readwrite');
      const done = settled(tx);
      // It may have been sent or removed while it waited for its turn.
      if (await result(tx.objectStore(ITEMS).getKey(id))) tx.objectStore(FILES).put(file, id);
      await done;
    },

    async remove(ids) {
      const tx = (await open()).transaction([ITEMS, FILES], 'readwrite');
      for (const id of ids) {
        tx.objectStore(ITEMS).delete(id);
        tx.objectStore(FILES).delete(id);
      }
      await settled(tx);
    },

    async clear() {
      const tx = (await open()).transaction([ITEMS, FILES], 'readwrite');
      tx.objectStore(ITEMS).clear();
      tx.objectStore(FILES).clear();
      await settled(tx);
    },

    async owns(id) {
      const tx = (await open()).transaction(ITEMS);
      const record = await result(tx.objectStore(ITEMS).get(id) as IDBRequest<StoredUpload | undefined>);
      return record?.owner === owner;
    },
  };
}
