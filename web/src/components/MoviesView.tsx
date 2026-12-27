import { Download, File as FileIcon, Film, Play, X } from 'lucide-react';
import { getProgressPercent } from '../lib/progress.ts';
import { formatBytes, formatDuration, normalizeExt } from '../lib/utils.ts';
import type { MediaItem, PlaybackProgress } from '../types.ts';
import { MediaThumb } from './MediaThumb.tsx';

interface MoviesViewProps {
  showNodeName: boolean;
  movies: MediaItem[];
  other: MediaItem[];
  progressMap: Record<string, PlaybackProgress>;
  onPlay: (item: MediaItem) => void;
  onClearProgress: (itemId: string) => void;
  allPlayableItems: MediaItem[];
}

export function MoviesView({
  showNodeName,
  movies,
  other,
  progressMap,
  onPlay,
  onClearProgress,
  allPlayableItems,
}: MoviesViewProps) {
  const continueItems = Object.values(progressMap)
    .sort((a, b) => b.updatedAt - a.updatedAt)
    .map((prog) => {
      const item = allPlayableItems.find((m) => m.id === prog.itemId);
      return item ? { item, progress: prog } : null;
    })
    .filter((entry): entry is { item: MediaItem; progress: PlaybackProgress } => entry !== null)
    .slice(0, 8);

  return (
    <div className="space-y-10">
      {/* Continue Watching */}
      {continueItems.length > 0 && (
        <section>
          <div className="mb-4 flex items-baseline justify-between">
            <h2 className="text-lg font-semibold tracking-tight text-zinc-100">
              Continue Watching
            </h2>
            <span className="text-xs text-zinc-500">
              Saved on this device
            </span>
          </div>

          <div className="no-scrollbar -mx-4 flex gap-4 overflow-x-auto px-4 pb-2 sm:mx-0 sm:px-0">
            {continueItems.map(({ item, progress }) => {
              const pct = getProgressPercent(progress);
              const remaining = Math.max(0, progress.duration - progress.currentTime);
              return (
                <article
                  key={item.id}
                  className="hairline-card group relative w-72 shrink-0 overflow-hidden rounded-2xl"
                >
                  <button
                    type="button"
                    onClick={() => onPlay(item)}
                    className="block w-full text-left focus:outline-none"
                  >
                    <div className="relative">
                      <MediaThumb
                        src={item.thumbUrl}
                        alt={item.title}
                        ext={item.ext}
                        size={item.size}
                        kind="video"
                        imgClassName="group-hover:scale-[1.03]"
                      />
                      <div className="absolute inset-0 bg-gradient-to-t from-black/80 via-black/15 to-transparent" />
                      <div className="absolute inset-0 flex items-center justify-center opacity-0 transition-opacity duration-200 group-hover:opacity-100">
                        <span className="flex h-11 w-11 items-center justify-center rounded-full border border-white/25 bg-black/55 text-white shadow-xl backdrop-blur-md">
                          <Play className="ml-0.5 h-4 w-4 fill-white" />
                        </span>
                      </div>

                      {/* Progress bar */}
                      <div className="absolute inset-x-0 bottom-0 h-1 bg-white/15">
                        <div
                          className="h-full bg-sky-400 shadow-[0_0_8px_rgba(56,189,248,0.8)]"
                          style={{ width: `${pct}%` }}
                        />
                      </div>
                    </div>

                    <div className="p-3.5">
                      <h3 className="truncate text-[13px] font-medium text-zinc-100">
                        {item.title}
                      </h3>
                      <p className="mt-0.5 text-[11px] text-zinc-500">
                        {formatDuration(remaining)} left
                      </p>
                      {showNodeName && item.nodeName && (
                        <span className="mt-1.5 inline-block max-w-full truncate rounded-full border border-white/[0.08] bg-white/[0.04] px-2 py-0.5 text-[10px] text-zinc-400">{item.nodeName}</span>
                      )}
                    </div>
                  </button>

                  <button
                    type="button"
                    onClick={(e) => {
                      e.stopPropagation();
                      onClearProgress(item.id);
                    }}
                    title="Remove from Continue Watching"
                    aria-label="Remove from Continue Watching"
                    className="absolute top-2.5 right-2.5 flex h-7 w-7 items-center justify-center rounded-full border border-white/15 bg-black/55 text-zinc-300 opacity-0 backdrop-blur-md transition-all hover:bg-black/80 hover:text-white group-hover:opacity-100 focus:opacity-100"
                  >
                    <X className="h-3.5 w-3.5" />
                  </button>
                </article>
              );
            })}
          </div>
        </section>
      )}

      {/* Movies Grid */}
      <section>
        <div className="mb-4 flex items-baseline justify-between">
          <h2 className="text-lg font-semibold tracking-tight text-zinc-100">Movies</h2>
          <span className="font-mono text-xs text-zinc-500">
            {movies.length} {movies.length === 1 ? 'item' : 'items'}
          </span>
        </div>

        {movies.length === 0 ? (
          <div className="flex flex-col items-center justify-center rounded-3xl border border-dashed border-white/[0.09] bg-[#111114]/50 px-6 py-20 text-center">
            <div className="mb-3 flex h-12 w-12 items-center justify-center rounded-2xl border border-white/[0.08] bg-white/[0.03] text-zinc-500">
              <Film className="h-5 w-5" strokeWidth={1.6} />
            </div>
            <p className="text-sm font-medium text-zinc-300">No movies found</p>
            <p className="mt-1 text-xs text-zinc-500">
              Add video files to your Movies folder and hit Refresh.
            </p>
          </div>
        ) : (
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
            {movies.map((movie) => {
              const progress = progressMap[movie.id];
              const pct = getProgressPercent(progress);
              return (
                <article
                  key={movie.id}
                  className="hairline-card group relative flex flex-col overflow-hidden rounded-2xl"
                >
                  <button
                    type="button"
                    onClick={() => onPlay(movie)}
                    className="relative block w-full text-left focus:outline-none"
                  >
                    <MediaThumb
                      src={movie.thumbUrl}
                      alt={movie.title}
                      ext={movie.ext}
                      size={movie.size}
                      kind="video"
                      imgClassName="group-hover:scale-[1.03]"
                    />

                    <div className="pointer-events-none absolute inset-0 bg-gradient-to-t from-black/75 via-transparent to-transparent opacity-80" />

                    {/* Hover play overlay */}
                    <div className="pointer-events-none absolute inset-0 flex items-center justify-center opacity-0 transition-opacity duration-200 group-hover:opacity-100">
                      <span className="flex h-12 w-12 items-center justify-center rounded-full border border-white/25 bg-black/55 text-white shadow-2xl backdrop-blur-md transition-transform duration-200 group-hover:scale-105">
                        <Play className="ml-0.5 h-5 w-5 fill-white" />
                      </span>
                    </div>

                    {/* Progress bar if started */}
                    {pct > 0 && (
                      <div className="absolute inset-x-0 bottom-0 h-1 bg-white/15">
                        <div
                          className="h-full bg-sky-400"
                          style={{ width: `${pct}%` }}
                        />
                      </div>
                    )}
                  </button>

                  <div className="flex items-start justify-between gap-2 p-3.5">
                    <button
                      type="button"
                      onClick={() => onPlay(movie)}
                      className="min-w-0 flex-1 text-left focus:outline-none"
                    >
                      <h3
                        title={movie.title}
                        className="truncate text-[13px] font-medium text-zinc-100 transition-colors group-hover:text-white"
                      >
                        {movie.title}
                      </h3>
                      <div className="mt-1 flex items-center gap-2 text-[11px] text-zinc-500">
                        <span className="rounded bg-white/[0.06] px-1.5 py-0.5 font-mono text-[10px] text-zinc-400">
                          {normalizeExt(movie.ext)}
                        </span>
                        <span className="font-mono">{formatBytes(movie.size)}</span>
                      </div>
                      {showNodeName && movie.nodeName && (
                        <span className="mt-1.5 inline-block max-w-full truncate rounded-full border border-white/[0.08] bg-white/[0.04] px-2 py-0.5 text-[10px] text-zinc-400">{movie.nodeName}</span>
                      )}
                    </button>

                    <a
                      href={movie.downloadUrl}
                      download={movie.name}
                      title={`Download ${movie.name}`}
                      aria-label={`Download ${movie.name}`}
                      onClick={(e) => e.stopPropagation()}
                      className="flex h-8 w-8 shrink-0 items-center justify-center rounded-xl border border-white/[0.07] bg-white/[0.03] text-zinc-400 transition-colors hover:border-white/[0.16] hover:bg-white/[0.09] hover:text-zinc-100"
                    >
                      <Download className="h-3.5 w-3.5" strokeWidth={1.8} />
                    </a>
                  </div>
                </article>
              );
            })}
          </div>
        )}
      </section>

      {/* Other files */}
      {other.length > 0 && (
        <section>
          <div className="mb-4 flex items-baseline justify-between">
            <h2 className="text-lg font-semibold tracking-tight text-zinc-100">
              Other Files
            </h2>
            <span className="font-mono text-xs text-zinc-500">{other.length}</span>
          </div>

          <div className="overflow-hidden rounded-2xl border border-white/[0.07] bg-[#111114]/80 divide-y divide-white/[0.05]">
            {other.map((file) => (
              <div
                key={file.id}
                className="flex items-center justify-between gap-4 px-4 py-3 transition-colors hover:bg-white/[0.03]"
              >
                <div className="flex min-w-0 items-center gap-3">
                  <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border border-white/[0.07] bg-white/[0.03] text-zinc-400">
                    <FileIcon className="h-4 w-4" strokeWidth={1.6} />
                  </div>
                  <div className="min-w-0">
                    <p className="truncate text-[13px] font-medium text-zinc-200">
                      {file.name}
                    </p>
                    <p className="font-mono text-[11px] text-zinc-500">
                      {normalizeExt(file.ext)} · {formatBytes(file.size)}
                    </p>
                    {showNodeName && file.nodeName && (
                      <span className="mt-1.5 inline-block max-w-full truncate rounded-full border border-white/[0.08] bg-white/[0.04] px-2 py-0.5 text-[10px] text-zinc-400">{file.nodeName}</span>
                    )}
                  </div>
                </div>

                <a
                  href={file.downloadUrl}
                  download={file.name}
                  className="flex shrink-0 items-center gap-1.5 rounded-full border border-white/[0.08] bg-white/[0.04] px-3 py-1.5 text-xs font-medium text-zinc-200 transition-colors hover:border-white/[0.18] hover:bg-white/[0.1]"
                >
                  <Download className="h-3.5 w-3.5" />
                  <span className="hidden sm:inline">Download</span>
                </a>
              </div>
            ))}
          </div>
        </section>
      )}
    </div>
  );
}
