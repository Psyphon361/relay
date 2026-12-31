import { useRef, useState, useSyncExternalStore, type DragEvent } from 'react';
import { FileUp, FolderOpen, UploadCloud, WifiOff, X } from 'lucide-react';
import { uploads } from '../lib/uploads.ts';
import { unfinished } from '../lib/uploadQueue.ts';
import { formatBytes, formatSpeed } from '../lib/utils.ts';
import { UploadList } from './UploadList.tsx';

interface DropViewProps {
  /** Host folder name, when it is known. */
  targetFolder?: string;
}

export function DropView({ targetFolder }: DropViewProps) {
  const inputRef = useRef<HTMLInputElement>(null);
  const [dragging, setDragging] = useState(false);
  const [subdir, setSubdir] = useState('');
  const { items, bytesPerSec, offline } = useSyncExternalStore(uploads.subscribe, uploads.getSnapshot);

  const uploading = items.some((item) => unfinished(item.status));
  const counted = items.filter((item) => item.status !== 'cancelled');
  const done = counted.filter((item) => item.status === 'saved' || item.status === 'already');
  // Files that stopped are not part of what is still being sent.
  const sending = items.filter((item) => unfinished(item.status) || item.status === 'saved');
  const total = sending.reduce((sum, item) => sum + item.size, 0);
  const loaded = sending.reduce((sum, item) => sum + item.loaded, 0);
  const percent = total ? (loaded / total) * 100 : 0;

  const addFiles = (files: FileList) => uploads.add(Array.from(files), subdir.trim());

  const handleDragOver = (e: DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    setDragging(true);
  };

  const handleDragLeave = (e: DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    setDragging(false);
  };

  const handleDrop = (e: DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    setDragging(false);
    if (e.dataTransfer.files?.length) {
      addFiles(e.dataTransfer.files);
    }
  };

  return (
    <div className="mx-auto max-w-2xl space-y-6">
      <div>
        <h2 className="text-lg font-semibold tracking-tight text-zinc-100">Drop</h2>
        <p className="mt-1 text-sm text-zinc-400">
          Send files straight to your host over the local network at full LAN speed.
        </p>
        {targetFolder && (
          <p className="mt-1 text-xs break-words text-zinc-500">
            Uploads land in{' '}
            <span className="font-medium text-zinc-300">
              {targetFolder}
              {subdir.trim() && `/${subdir.trim().replace(/^\/+|\/+$/g, '')}`}
            </span>
          </p>
        )}
      </div>

      {/* Optional Subdirectory */}
      <div className="flex items-center gap-2.5 rounded-2xl border border-white/[0.08] bg-[#111114] px-3.5 py-2.5">
        <FolderOpen className="h-4 w-4 shrink-0 text-zinc-500" strokeWidth={1.7} />
        <input
          type="text"
          value={subdir}
          onChange={(e) => setSubdir(e.target.value)}
          placeholder="Subfolder, created if missing (optional)"
          aria-label="Subfolder for the files you add next"
          className="w-full bg-transparent text-[13px] text-zinc-100 placeholder:text-zinc-500 focus:outline-none"
        />
      </div>

      {/* Drop Zone */}
      <div
        onDragOver={handleDragOver}
        onDragLeave={handleDragLeave}
        onDrop={handleDrop}
        onClick={() => inputRef.current?.click()}
        role="button"
        tabIndex={0}
        onKeyDown={(e) => {
          if (e.key === 'Enter' || e.key === ' ') {
            e.preventDefault();
            inputRef.current?.click();
          }
        }}
        className={`relative flex flex-col items-center justify-center rounded-3xl border border-dashed px-6 py-12 text-center transition-all duration-200 select-none focus-visible:outline-2 focus-visible:outline-sky-400 sm:py-16 ${
          dragging
            ? 'cursor-copy border-sky-400/70 bg-sky-500/[0.07] shadow-[0_0_40px_-10px_rgba(56,189,248,0.35)]'
            : 'cursor-pointer border-white/[0.14] bg-[#111114]/70 hover:border-white/[0.25] hover:bg-[#151519]'
        }`}
      >
        <input
          ref={inputRef}
          type="file"
          multiple
          className="hidden"
          onChange={(e) => {
            if (e.target.files?.length) {
              addFiles(e.target.files);
              e.target.value = '';
            }
          }}
        />

        <div
          className={`mb-4 flex h-14 w-14 items-center justify-center rounded-2xl border transition-colors ${
            dragging
              ? 'border-sky-400/40 bg-sky-400/15 text-sky-300'
              : 'border-white/[0.1] bg-white/[0.04] text-zinc-300'
          }`}
        >
          <UploadCloud className="h-6 w-6" strokeWidth={1.6} />
        </div>

        <p className="text-[15px] font-medium text-zinc-100">
          {dragging ? (
            'Release to upload'
          ) : (
            <>
              <span className="sm:hidden">Tap to choose files</span>
              <span className="hidden sm:inline">Drop files here or click to browse</span>
            </>
          )}
        </p>
        <p className="mt-1.5 text-xs text-zinc-500">{uploading ? 'You can add more while these upload' : 'You can select several files at once'}</p>
      </div>

      {/* Overall progress */}
      {uploading && (
        <div className="animate-scale-in rounded-2xl border border-sky-400/25 bg-[#11131a] p-5 shadow-lg">
          <div className="flex items-center justify-between gap-3">
            <p className="flex min-w-0 items-center gap-2 text-sm font-medium text-zinc-100">
              <FileUp className="h-4 w-4 shrink-0 text-sky-400" />
              <span>{done.length} of {counted.length} {counted.length === 1 ? 'file' : 'files'}</span>
            </p>
            <button
              type="button"
              onClick={() => uploads.cancelAll()}
              className="flex shrink-0 items-center gap-1 rounded-full border border-white/[0.12] bg-white/[0.05] px-3 py-1.5 text-xs font-medium text-zinc-300 transition-colors hover:border-rose-400/40 hover:bg-rose-500/15 hover:text-rose-200"
            >
              <X className="h-3.5 w-3.5" />
              <span>Cancel all</span>
            </button>
          </div>
          <div
            role="progressbar"
            aria-label="All files"
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={Math.floor(percent)}
            className="mt-4 h-2 w-full overflow-hidden rounded-full bg-white/[0.08]"
          >
            <div
              className="h-full rounded-full bg-gradient-to-r from-sky-500 to-cyan-300 transition-[width] duration-150"
              style={{ width: `${percent}%` }}
            />
          </div>
          <div className="mt-2.5 flex items-center justify-between font-mono text-[11px] text-zinc-400">
            <span>
              {formatBytes(loaded)} / {formatBytes(total)}
            </span>
            <div className="flex items-center gap-3">
              <span className="text-sky-300">{formatSpeed(bytesPerSec)}</span>
              <span>{Math.floor(percent)}%</span>
            </div>
          </div>
          {offline && (
            <p role="alert" className="mt-3 flex items-center gap-2 text-xs text-amber-200">
              <WifiOff className="h-4 w-4 shrink-0" /> The host cannot be reached. Uploads continue when it is back.
            </p>
          )}
        </div>
      )}

      {items.length > 0 && <UploadList items={items} />}
    </div>
  );
}
