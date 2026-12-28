import { useRef, useState, type DragEvent } from 'react';
import {
  AlertCircle,
  CheckCircle2,
  FileUp,
  FolderOpen,
  UploadCloud,
  X,
} from 'lucide-react';
import { ApiError, uploadFiles, type UploadHandle } from '../lib/api.ts';
import { formatBytes, formatSpeed } from '../lib/utils.ts';
import type { UploadResultFile } from '../types.ts';

interface DropViewProps {
  onUploadComplete: () => void;
  /** Host folder name, when it is known. */
  targetFolder?: string;
}

interface ActiveUpload {
  fileNames: string[];
  fileCount: number;
  loaded: number;
  total: number;
  percent: number;
  bytesPerSec: number;
}

export function DropView({ onUploadComplete, targetFolder }: DropViewProps) {
  const inputRef = useRef<HTMLInputElement>(null);
  const uploadHandleRef = useRef<UploadHandle | null>(null);

  const [dragging, setDragging] = useState(false);
  const [subdir, setSubdir] = useState('');
  const [activeUpload, setActiveUpload] = useState<ActiveUpload | null>(null);
  const [history, setHistory] = useState<UploadResultFile[]>([]);
  const [error, setError] = useState<string | null>(null);

  const startUpload = async (fileList: FileList | File[]) => {
    const files = Array.from(fileList);
    if (files.length === 0 || activeUpload) return;

    const totalSize = files.reduce((sum, f) => sum + f.size, 0);
    setError(null);
    setActiveUpload({
      fileNames: files.map((f) => f.name),
      fileCount: files.length,
      loaded: 0,
      total: totalSize,
      percent: 0,
      bytesPerSec: 0,
    });

    const handle = uploadFiles(files, subdir, (info) => {
      setActiveUpload((prev) =>
        prev
          ? {
              ...prev,
              loaded: info.loaded,
              total: info.total || totalSize,
              percent: info.percent,
              bytesPerSec: info.bytesPerSec,
            }
          : null,
      );
    });
    uploadHandleRef.current = handle;

    try {
      const res = await handle.promise;
      setHistory((prev) => [...res.uploaded, ...prev]);
      setActiveUpload(null);
      uploadHandleRef.current = null;
      onUploadComplete();
    } catch (err) {
      uploadHandleRef.current = null;
      setActiveUpload(null);
      if (err instanceof ApiError && err.code === 'aborted') {
        setError('Upload cancelled.');
      } else if (err instanceof ApiError && err.code === 'read_only') {
        setError('Uploads are disabled because Relay is running in read-only mode.');
      } else if (err instanceof ApiError && err.code === 'invalid_path') {
        setError('That subfolder name cannot be used. Check it for hidden names or special characters, or leave the field empty.');
      } else if (err instanceof Error) {
        setError(err.message);
      } else {
        setError('Upload failed.');
      }
    }
  };

  const handleCancel = () => {
    uploadHandleRef.current?.abort();
  };

  const handleDragOver = (e: DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    if (!activeUpload) setDragging(true);
  };

  const handleDragLeave = (e: DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    setDragging(false);
  };

  const handleDrop = (e: DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    setDragging(false);
    if (e.dataTransfer.files?.length) {
      void startUpload(e.dataTransfer.files);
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
          disabled={Boolean(activeUpload)}
          onChange={(e) => setSubdir(e.target.value)}
          placeholder="Subfolder, created if missing (optional)"
          className="w-full bg-transparent text-[13px] text-zinc-100 placeholder:text-zinc-500 focus:outline-none disabled:opacity-50"
        />
      </div>

      {/* Drop Zone */}
      <div
        onDragOver={handleDragOver}
        onDragLeave={handleDragLeave}
        onDrop={handleDrop}
        onClick={() => {
          if (!activeUpload) inputRef.current?.click();
        }}
        role="button"
        tabIndex={0}
        onKeyDown={(e) => {
          if ((e.key === 'Enter' || e.key === ' ') && !activeUpload) {
            e.preventDefault();
            inputRef.current?.click();
          }
        }}
        className={`relative flex flex-col items-center justify-center rounded-3xl border border-dashed px-6 py-12 text-center transition-all duration-200 select-none focus-visible:outline-2 focus-visible:outline-sky-400 sm:py-16 ${
          activeUpload
            ? 'cursor-default border-white/[0.1] bg-[#111114]/70'
            : dragging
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
              void startUpload(e.target.files);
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
        <p className="mt-1.5 text-xs text-zinc-500">You can select several files at once</p>
      </div>

      {/* Active Upload Progress */}
      {activeUpload && (
        <div className="animate-scale-in rounded-2xl border border-sky-400/25 bg-[#11131a] p-5 shadow-lg">
          <div className="flex items-start justify-between gap-3">
            <div className="min-w-0">
              <div className="flex items-center gap-2">
                <FileUp className="h-4 w-4 shrink-0 text-sky-400" />
                <p className="truncate text-sm font-medium text-zinc-100">
                  Uploading {activeUpload.fileCount}{' '}
                  {activeUpload.fileCount === 1 ? 'file' : 'files'}
                </p>
              </div>
              <p className="mt-1 truncate text-xs text-zinc-500">
                {activeUpload.fileNames.join(', ')}
              </p>
            </div>

            <button
              type="button"
              onClick={handleCancel}
              className="flex shrink-0 items-center gap-1 rounded-full border border-white/[0.12] bg-white/[0.05] px-3 py-1 text-xs font-medium text-zinc-300 transition-colors hover:border-rose-400/40 hover:bg-rose-500/15 hover:text-rose-200"
            >
              <X className="h-3.5 w-3.5" />
              <span>Cancel</span>
            </button>
          </div>

          {/* Progress bar */}
          <div className="mt-4 h-2 w-full overflow-hidden rounded-full bg-white/[0.08]">
            <div
              className="h-full rounded-full bg-gradient-to-r from-sky-500 to-cyan-300 transition-[width] duration-150"
              style={{ width: `${activeUpload.percent}%` }}
            />
          </div>

          <div className="mt-2.5 flex items-center justify-between font-mono text-[11px] text-zinc-400">
            <span>
              {formatBytes(activeUpload.loaded)} / {formatBytes(activeUpload.total)}
            </span>
            <div className="flex items-center gap-3">
              <span className="text-sky-300">{formatSpeed(activeUpload.bytesPerSec)}</span>
              <span>{Math.round(activeUpload.percent)}%</span>
            </div>
          </div>
        </div>
      )}

      {/* Error Banner */}
      {error && (
        <div
          role="alert"
          className="flex items-center gap-2.5 rounded-2xl border border-rose-500/25 bg-rose-500/10 px-4 py-3 text-xs text-rose-200"
        >
          <AlertCircle className="h-4 w-4 shrink-0 text-rose-400" />
          <span>{error}</span>
        </div>
      )}

      {/* Completed Uploads */}
      {history.length > 0 && (
        <section className="space-y-3">
          <div className="flex items-center justify-between">
            <h3 className="text-xs font-medium tracking-wider text-zinc-500 uppercase">
              Uploaded this session
            </h3>
            <button
              type="button"
              onClick={() => setHistory([])}
              className="text-[11px] text-zinc-500 hover:text-zinc-300"
            >
              Clear
            </button>
          </div>

          <div className="divide-y divide-white/[0.05] overflow-hidden rounded-2xl border border-white/[0.07] bg-[#111114]/80">
            {history.map((item, i) => (
              <div
                key={`${item.relPath}-${i}`}
                className="flex items-center justify-between gap-3 px-4 py-3"
              >
                <div className="flex min-w-0 items-center gap-3">
                  <CheckCircle2 className="h-4 w-4 shrink-0 text-emerald-400" />
                  <div className="min-w-0">
                    <p className="truncate text-[13px] font-medium text-zinc-100">
                      {item.name}
                    </p>
                    <p className="truncate font-mono text-[11px] text-zinc-500">
                      {item.relPath}
                    </p>
                  </div>
                </div>
                <span className="shrink-0 font-mono text-[11px] text-zinc-400">
                  {formatBytes(item.size)}
                </span>
              </div>
            ))}
          </div>
        </section>
      )}
    </div>
  );
}
