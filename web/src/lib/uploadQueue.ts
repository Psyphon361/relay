import { ApiError } from './api.ts';
import { MAX_COPY_BYTES, newId, type StoredUpload, type UploadStore } from './uploadStore.ts';

/** Files up to this size are sent several at a time, ahead of larger ones. */
export const SMALL_FILE_BYTES = 50 * 1024 * 1024;
const DEFAULT_PARALLEL = 3;
const MAX_ATTEMPTS = 3;
const CHECK_BATCH = 500;
const RECONNECT_MS = 5000;
/** A little longer than the host waits, so that its answer wins. */
const STALL_MS = 75_000;
const PROGRESS_MS = 150;
/** How long the browser's storage may take before uploads go on without it. */
const STORE_MS = 5000;

export type UploadStatus =
  | 'waiting'
  | 'uploading'
  | 'saving'
  | 'saved'
  | 'already'
  | 'failed'
  | 'cancelled'
  /** Unfinished before a reload, and the browser no longer has the file. */
  | 'missing';

export interface UploadItem {
  id: string;
  name: string;
  size: number;
  modified: number;
  subdir: string;
  status: UploadStatus;
  loaded: number;
  /** An error code from the host, or one of this queue's own. */
  error?: string;
  /** Where the host saved the file. */
  relPath?: string;
}

export interface UploadSnapshot {
  items: UploadItem[];
  bytesPerSec: number;
  /** The host cannot be reached. Uploads continue when it can. */
  offline: boolean;
}

export interface UploadHandle {
  promise: Promise<{ relPath: string }>;
  abort: () => void;
}

export interface UploadTransport {
  send(item: UploadItem, file: Blob, attempt: string, onProgress: (loaded: number) => void, onSent: () => void): UploadHandle;
  /** Returns the saved path of each file, or an empty string. */
  check(subdir: string, files: UploadItem[]): Promise<string[]>;
  /** The error code of a refused attempt, or an empty string. */
  refusal(attempt: string): Promise<string>;
  reachable(): Promise<boolean>;
}

interface Entry {
  item: UploadItem;
  added: number;
  file?: Blob;
  handle?: UploadHandle;
  /** Settles once the browser has recorded this upload; false if it cannot. */
  recorded?: Promise<boolean>;
  /** The host has been asked whether it already has this file. */
  checked: boolean;
  /** Being looked into after an interruption; not to be started yet. */
  held: boolean;
  attempts: number;
  progressAt: number;
  /** The page was in the background during this attempt. */
  hidden: boolean;
}

const interruptions = new Set(['network_error', 'upload_stalled', 'aborted']);

const active = (status: UploadStatus) => status === 'uploading' || status === 'saving';
export const unfinished = (status: UploadStatus) => status === 'waiting' || active(status);

/**
 * Picks what to send next. Small files go first, in the order they were added.
 * Large files follow one at a time, smallest first. A small file added while a
 * large one is on its way does not wait for it.
 */
export function pickNext(items: readonly UploadItem[], ready: (item: UploadItem) => boolean, parallel: number): UploadItem | undefined {
  const running = items.filter((item) => active(item.status));
  if (running.length >= parallel) return undefined;
  const waiting = items.filter((item) => item.status === 'waiting' && ready(item));
  const small = waiting.find((item) => item.size <= SMALL_FILE_BYTES);
  if (small) return small;
  if (running.some((item) => item.size > SMALL_FILE_BYTES)) return undefined;
  return waiting.reduce<UploadItem | undefined>((best, item) => (!best || item.size < best.size ? item : best), undefined);
}

/** One spelling for each subfolder, so that its files stay together. */
export function cleanFolder(folder: string): string {
  return folder.trim().replace(/\\/g, '/').replace(/^\/+|\/+$/g, '');
}

export interface UploadTotals {
  /** Files that have arrived, out of all that were not cancelled. */
  done: number;
  count: number;
  failed: number;
  loaded: number;
  size: number;
  percent: number;
}

export function totals(items: readonly UploadItem[]): UploadTotals {
  const has = (...statuses: UploadStatus[]) => items.filter((item) => statuses.includes(item.status));
  // Files that stopped are not part of what is still being sent.
  const sending = has('waiting', 'uploading', 'saving', 'saved');
  const size = sending.reduce((sum, item) => sum + item.size, 0);
  const loaded = sending.reduce((sum, item) => sum + item.loaded, 0);
  return {
    done: has('saved', 'already').length,
    count: items.length - has('cancelled').length,
    failed: has('failed').length,
    loaded,
    size,
    percent: size ? (loaded / size) * 100 : 0,
  };
}

/** What a browser reveals about a file. The host compares the same details. */
const sameFile = (a: UploadItem, b: { name: string; size: number; modified: number; subdir: string }) =>
  a.name === b.name && a.size === b.size && a.modified === b.modified && a.subdir === b.subdir;

export class UploadQueue {
  private entries: Entry[] = [];
  private listeners = new Set<() => void>();
  private snapshot: UploadSnapshot = { items: [], bytesPerSec: 0, offline: false };
  private transport: UploadTransport;
  private store: UploadStore | null;
  private storeMs: number;
  private node = '';
  private parallel = DEFAULT_PARALLEL;
  private ready = false;
  private offline = false;
  private background = false;
  private savedSinceIdle = 0;
  private emitTimer: ReturnType<typeof setTimeout> | undefined;
  private watchTimer: ReturnType<typeof setInterval> | undefined;
  private reconnectTimer: ReturnType<typeof setTimeout> | undefined;
  private sentBytes = 0;
  private speedAt = 0;
  private speedBytes = 0;
  /** Called when everything has been dealt with, with the number of saved files. */
  onIdle: ((saved: number) => void) | undefined;

  constructor(transport: UploadTransport, store: UploadStore | null, storeMs = STORE_MS) {
    this.transport = transport;
    this.store = store;
    this.storeMs = storeMs;
  }

  /** Waits for the browser's storage, and stops using it if it never answers. */
  private async stored<T>(work: Promise<T>, otherwise: T): Promise<T> {
    const settled = work.catch(() => otherwise);
    // In steps, because time during which a phone froze the page does not count.
    for (let step = 0; step < 5; step++) {
      const answer = await Promise.race([settled, new Promise<typeof this>((resolve) => setTimeout(() => resolve(this), this.storeMs / 5))]);
      if (answer !== this) return answer as T;
    }
    this.store = null;
    return otherwise;
  }

  subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => { this.listeners.delete(listener); };
  };

  getSnapshot = () => this.snapshot;

  /** Call when this browser may upload, and again when the setting changes. */
  async start(node: string, parallel: number | undefined) {
    this.parallel = parallel || DEFAULT_PARALLEL;
    const known = this.node === node;
    this.node = node;
    this.ready = true;
    if (!known) {
      const restored = this.store ? await this.stored(this.store.restore(node), []) : [];
      for (const { file, added, state, error, ...record } of restored) {
        if (this.entries.some((entry) => entry.item.id === record.id)) continue;
        const status = state === 'cancelled' ? 'cancelled' : !file ? 'missing' : state === 'failed' ? 'failed' : 'waiting';
        const { id, name, size, modified, subdir } = record;
        const entry = this.entry({ id, name, size, modified, subdir, status, loaded: 0, error }, added, file);
        entry.recorded = Promise.resolve(true);
        this.entries.push(entry);
      }
      this.emit();
    }
    void this.check();
  }

  private entry(item: UploadItem, added: number, file?: Blob): Entry {
    return { item, added, file, checked: false, held: false, attempts: 0, progressAt: 0, hidden: false };
  }

  add(files: Iterable<File>, folder: string) {
    const subdir = cleanFolder(folder);
    const now = Date.now();
    const touched: Entry[] = [];
    let index = 0;
    for (const file of files) {
      const details = { name: file.name, size: file.size, modified: file.lastModified, subdir };
      // A phone may report a new date for the same photo, so the name and size
      // are enough to continue one that was interrupted.
      const missing = this.entries.filter((e) => e.item.status === 'missing' && e.item.name === file.name && e.item.size === file.size && !touched.includes(e));
      let entry = missing.find((e) => e.item.modified === file.lastModified) ?? missing[0]
        ?? this.entries.find((e) => sameFile(e.item, details));
      if (entry && unfinished(entry.item.status)) continue;
      if (entry) {
        this.requeue(entry, file);
      } else {
        entry = this.entry({ id: newId(), ...details, status: 'waiting', loaded: 0 }, now + index++ / 1000, file);
        this.entries.push(entry);
      }
      touched.push(entry);
    }
    if (!touched.length) return;
    this.emit();
    void this.remember(touched);
    void this.check();
  }

  private requeue(entry: Entry, file: Blob | undefined = entry.file) {
    entry.file = file;
    entry.checked = false;
    entry.attempts = 0;
    this.set(entry, { status: 'waiting', loaded: 0, error: undefined, relPath: undefined });
  }

  /** Stops one upload, which can be retried. */
  cancel(id: string) {
    this.cancelEntries(this.entries.filter((e) => e.item.id === id));
  }

  /** Stops everything unfinished, in one subfolder or in all of them. */
  cancelAll(subdir?: string) {
    this.cancelEntries(this.inFolder(subdir));
  }

  private cancelEntries(entries: Entry[]) {
    const stopped = entries.filter((e) => e.item.status === 'waiting' || e.item.status === 'uploading');
    for (const entry of stopped) {
      this.stop(entry);
      this.set(entry, { status: 'cancelled', loaded: 0, error: undefined });
    }
    void this.persist(stopped);
    this.pump();
  }

  /** Takes a file off the list, stopping it if necessary. */
  remove(id: string) {
    this.removeEntries(this.entries.filter((e) => e.item.id === id && e.item.status !== 'saving'));
  }

  private inFolder(subdir: string | undefined) {
    return subdir === undefined ? this.entries : this.entries.filter((e) => e.item.subdir === subdir);
  }

  /** Removes everything that is not still on its way. */
  clear(subdir?: string) {
    this.removeEntries(this.inFolder(subdir).filter((e) => !unfinished(e.item.status)));
  }

  private removeEntries(gone: Entry[]) {
    if (!gone.length) return;
    for (const entry of gone) this.stop(entry);
    this.entries = this.entries.filter((e) => !gone.includes(e));
    void this.forget(gone);
    this.pump();
  }

  retry(id: string) {
    this.retryEntries(this.entries.filter((e) => e.item.id === id));
  }

  retryAll(status: 'failed' | 'cancelled', subdir?: string) {
    this.retryEntries(this.inFolder(subdir).filter((e) => e.item.status === status));
  }

  private retryEntries(entries: Entry[]) {
    const retried = entries.filter((e) => e.item.status === 'failed' || e.item.status === 'cancelled');
    for (const entry of retried) {
      if (entry.file) this.requeue(entry);
      else this.set(entry, { status: 'missing', error: undefined });
    }
    this.emit();
    void this.persist(retried);
    void this.check();
  }

  /** Sends a file although the host already has it. */
  sendAnyway(id: string) {
    const entry = this.entries.find((e) => e.item.id === id && e.item.status === 'already');
    if (!entry) return;
    this.requeue(entry);
    entry.checked = true;
    void this.remember([entry]);
    this.pump();
  }

  /** Forgets everything, here and in the browser's storage. Call after logging out. */
  reset() {
    this.ready = false;
    for (const entry of this.entries) this.stop(entry);
    this.entries = [];
    this.savedSinceIdle = 0;
    void this.store?.clear().catch(() => undefined);
    this.emit();
  }

  /** Call when the page comes back to the front or the network returns. */
  wake() {
    this.background = false;
    // Time spent in the background does not count as a stall.
    const now = Date.now();
    for (const entry of this.entries) entry.progressAt = now;
    if (this.offline) void this.reconnect();
    else this.pump();
  }

  /** Call when the page goes to the background, where phones stop uploads. */
  sleep() {
    this.background = true;
    for (const entry of this.entries) if (active(entry.item.status)) entry.hidden = true;
  }

  private stop(entry: Entry) {
    const handle = entry.handle;
    entry.handle = undefined;
    entry.held = false;
    handle?.abort();
  }

  private set(entry: Entry, change: Partial<UploadItem>) {
    entry.item = { ...entry.item, ...change };
  }

  /** Asks the host which waiting files it has, then starts sending the rest. */
  private async check() {
    this.pump();
    if (!this.ready || this.offline) return;
    const groups = new Map<string, Entry[]>();
    for (const entry of this.entries) {
      if (entry.item.status !== 'waiting' || entry.checked || entry.held) continue;
      entry.held = true;
      const group = groups.get(entry.item.subdir);
      if (group) group.push(entry);
      else groups.set(entry.item.subdir, [entry]);
    }
    for (const [subdir, group] of groups) {
      for (let i = 0; i < group.length; i += CHECK_BATCH) {
        const batch = group.slice(i, i + CHECK_BATCH);
        let saved: string[] = [];
        try {
          saved = await this.transport.check(subdir, batch.map((e) => e.item));
        } catch (error) {
          const status = error instanceof ApiError ? error.status : 0;
          if (!status || status === 401) {
            // Sending now could leave a second copy on the host, so ask again once
            // it is back, or once the page has asked for the PIN.
            for (const e of [...groups.values()].flat()) e.held = false;
            if (status) {
              this.ready = false;
            } else if (this.ready) {
              this.offline = true;
              this.reconnectSoon();
            }
            this.emit();
            return;
          }
          // For any other reason, sending the file finds out what is wrong.
        }
        const found: Entry[] = [];
        batch.forEach((entry, n) => {
          entry.held = false;
          entry.checked = true;
          if (entry.item.status !== 'waiting' || !saved[n]) return;
          this.set(entry, { status: 'already', relPath: saved[n], loaded: 0 });
          found.push(entry);
        });
        void this.forget(found);
        this.pump();
      }
    }
  }

  private pump() {
    if (this.ready && !this.offline) {
      const items = () => this.entries.map((e) => e.item);
      const ready = new Set(this.entries.filter((e) => e.checked && !e.held && e.file).map((e) => e.item.id));
      for (let next = pickNext(items(), (i) => ready.has(i.id), this.parallel); next; next = pickNext(items(), (i) => ready.has(i.id), this.parallel)) {
        const { id } = next;
        void this.send(this.entries.find((e) => e.item.id === id)!);
      }
    }
    if (!this.entries.some((e) => unfinished(e.item.status)) && this.savedSinceIdle) {
      const saved = this.savedSinceIdle;
      this.savedSinceIdle = 0;
      this.onIdle?.(saved);
    }
    this.emit();
  }

  private async send(entry: Entry) {
    this.set(entry, { status: 'uploading', loaded: 0, error: undefined });
    entry.hidden = this.background;
    entry.progressAt = Date.now();
    this.watch();
    const { id } = entry.item;
    // Another tab may have continued this upload while the phone had this one
    // frozen. A failing store says nothing, so it does not stop the upload.
    const mine = async () => !(await entry.recorded) || !this.store || this.store.owns(id);
    if (this.store && !(await this.stored(mine(), true))) {
      if (this.entries.includes(entry) && entry.item.status === 'uploading' && !entry.handle) {
        this.entries = this.entries.filter((e) => e !== entry);
        this.pump();
      }
      return;
    }
    if (!this.entries.includes(entry) || entry.item.status !== 'uploading' || entry.handle || !entry.file) return;
    let counted = 0;
    const attempt = newId();
    const handle = this.transport.send(entry.item, entry.file, attempt, (sent) => {
      if (entry.handle !== handle) return;
      const loaded = Math.min(sent, entry.item.size);
      this.sentBytes += Math.max(0, loaded - counted);
      counted = Math.max(counted, loaded);
      entry.progressAt = Date.now();
      this.set(entry, { loaded });
      this.emitSoon();
    }, () => {
      if (entry.handle !== handle) return;
      this.set(entry, { status: 'saving', loaded: entry.item.size });
      this.emit();
    });
    entry.handle = handle;
    try {
      const { relPath } = await handle.promise;
      if (entry.handle !== handle) return;
      entry.handle = undefined;
      entry.file = undefined;
      this.savedSinceIdle++;
      this.set(entry, { status: 'saved', relPath, loaded: entry.item.size });
      void this.forget([entry]);
    } catch (error) {
      if (entry.handle !== handle) return;
      entry.handle = undefined;
      await this.failed(entry, error, attempt);
    }
    this.pump();
  }

  private async failed(entry: Entry, error: unknown, attempt: string) {
    let code = error instanceof ApiError ? error.code ?? `http_${error.status}` : 'upload_failed';
    if (error instanceof ApiError && error.status === 401) {
      // The page asks for the PIN and starts the queue again afterwards.
      this.ready = false;
      this.set(entry, { status: 'waiting', loaded: 0 });
      return;
    }
    // A refusal often reaches a browser that is still sending as a broken
    // connection, so ask. The other codes only say that it broke.
    if (interruptions.has(code)) {
      entry.held = true;
      this.set(entry, { status: 'waiting', loaded: 0 });
      const refusal = await this.transport.refusal(attempt).catch(() => '');
      if (!entry.held || entry.item.status !== 'waiting') return;
      entry.held = false;
      if (refusal && refusal !== 'invalid_upload') code = refusal;
    }
    if (code === 'disk_full' || code === 'read_only') {
      // Every other file would be sent for nothing.
      const stopped = this.entries.filter((e) => e === entry || e.item.status === 'waiting');
      for (const e of stopped) this.set(e, { status: 'failed', loaded: 0, error: code });
      void this.persist(stopped);
      return;
    }
    if (!interruptions.has(code)) {
      this.set(entry, { status: 'failed', loaded: 0, error: code });
      void this.persist([entry]);
      return;
    }
    // Interrupted. Find out whether the network, the file or the host is to blame.
    this.set(entry, { status: 'waiting', loaded: 0 });
    entry.held = true;
    this.emit();
    const [reachable, readable] = await Promise.all([this.transport.reachable(), canRead(entry.file)]);
    if (!entry.held || entry.item.status !== 'waiting') return;
    entry.held = false;
    // The host may have saved it before the connection was lost.
    entry.checked = false;
    if (!readable) {
      this.set(entry, { status: 'failed', error: 'unreadable' });
      entry.file = undefined;
      void this.persist([entry]);
    } else if (!reachable) {
      this.offline = true;
      this.reconnectSoon();
    } else if (!entry.hidden && ++entry.attempts >= MAX_ATTEMPTS) {
      this.set(entry, { status: 'failed', error: 'network_error' });
      void this.persist([entry]);
    } else {
      void this.check();
    }
  }

  private reconnectSoon() {
    clearTimeout(this.reconnectTimer);
    this.reconnectTimer = setTimeout(() => void this.reconnect(), RECONNECT_MS);
  }

  private async reconnect() {
    clearTimeout(this.reconnectTimer);
    if (!this.offline) return;
    if (await this.transport.reachable()) {
      this.offline = false;
      for (const entry of this.entries) entry.attempts = 0;
      void this.check();
    } else {
      this.reconnectSoon();
    }
  }

  /** Ends uploads that stopped moving without an error, as after a lost network. */
  private watch() {
    this.watchTimer ??= setInterval(() => {
      const now = Date.now();
      const uploading = this.entries.filter((e) => e.item.status === 'uploading');
      if (!this.entries.some((e) => active(e.item.status))) {
        clearInterval(this.watchTimer);
        this.watchTimer = undefined;
      }
      for (const entry of uploading) if (now - entry.progressAt > STALL_MS) entry.handle?.abort();
    }, RECONNECT_MS);
  }

  private record({ item, added }: Entry): Omit<StoredUpload, 'owner'> {
    const { id, name, size, modified, subdir, status, error } = item;
    const state = status === 'failed' || status === 'cancelled' ? status : 'unfinished';
    return { id, node: this.node, added, name, size, modified, subdir, state, error };
  }

  private async persist(entries: Entry[]) {
    if (!entries.length || !this.store) return;
    const recorded = this.store.save(entries.map((e) => this.record(e))).then(() => true, () => false);
    for (const entry of entries) entry.recorded = recorded;
    await recorded;
  }

  /** Saves the list at once, then copies small files one by one. */
  private async remember(entries: Entry[]) {
    await this.persist(entries);
    for (const { item, file } of [...entries]) {
      if (!file || item.size > MAX_COPY_BYTES) continue;
      const current = this.entries.find((e) => e.item.id === item.id);
      if (!current || current.item.status === 'saved' || current.item.status === 'already') continue;
      try {
        await this.store?.copyFile(item.id, file);
      } catch {
        // Out of space or not allowed. The file is still listed after a reload.
      }
    }
  }

  private async forget(entries: Entry[]) {
    if (entries.length) await this.store?.remove(entries.map((e) => e.item.id)).catch(() => undefined);
  }

  private emitSoon() {
    this.emitTimer ??= setTimeout(() => this.emit(), PROGRESS_MS);
  }

  private emit() {
    clearTimeout(this.emitTimer);
    this.emitTimer = undefined;
    const now = Date.now();
    let { bytesPerSec } = this.snapshot;
    if (!this.entries.some((e) => active(e.item.status))) {
      bytesPerSec = 0;
      this.speedAt = 0;
    } else if (!this.speedAt) {
      this.speedAt = now;
      this.speedBytes = this.sentBytes;
    } else if (now - this.speedAt >= 500) {
      const current = (this.sentBytes - this.speedBytes) / ((now - this.speedAt) / 1000);
      bytesPerSec = bytesPerSec ? bytesPerSec * 0.65 + current * 0.35 : current;
      this.speedAt = now;
      this.speedBytes = this.sentBytes;
    }
    this.snapshot = { items: this.entries.map((e) => e.item), bytesPerSec, offline: this.offline };
    for (const listener of this.listeners) listener();
  }
}

/** False for folders, and for files changed or deleted since they were picked. */
async function canRead(file: Blob | undefined): Promise<boolean> {
  try {
    await file!.slice(0, 1).arrayBuffer();
    return true;
  } catch {
    return false;
  }
}
