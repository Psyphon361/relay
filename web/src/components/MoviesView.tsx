import { useMemo, useState } from 'react';
import { ChevronRight, Download, File as FileIcon, Film, FolderPlus, Play, X } from 'lucide-react';
import { buildFolders, parentPath, type RootName } from '../lib/folders.ts';
import { getProgressPercent } from '../lib/progress.ts';
import { episodeTitle, parseReleaseName } from '../lib/titles.ts';
import { formatBytes, formatDuration, formatEpisodeCode, normalizeExt } from '../lib/utils.ts';
import type { MediaItem, PlaybackProgress, Show } from '../types.ts';
import { FolderView } from './FolderView.tsx';
import { LayoutSwitch, useLayout } from './LayoutSwitch.tsx';
import { MediaList, useSorted, type ListRow } from './MediaList.tsx';
import { MediaThumb } from './MediaThumb.tsx';

const layouts = ['grid', 'list', 'folders'] as const;

interface MoviesViewProps {
  rootName: RootName;
  showNodeName: boolean;
  movies: MediaItem[];
  other: MediaItem[];
  shows: Show[];
  progressMap: Record<string, PlaybackProgress>;
  onPlay: (item: MediaItem) => void;
  onClearProgress: (itemId: string) => void;
  allPlayableItems: MediaItem[];
  onDownload: (item: MediaItem) => void;
  onAddFolders?: () => void;
  firstRun?: boolean;
}

export function MoviesView({
  rootName,
  showNodeName,
  movies,
  other,
  shows,
  progressMap,
  onPlay,
  onClearProgress,
  allPlayableItems,
  onDownload,
  onAddFolders,
  firstRun,
}: MoviesViewProps) {
  const [showOther, setShowOther] = useState(false);
  const [layout, setLayout] = useLayout('movies', layouts);
  const folders = useMemo(() => buildFolders(movies, rootName, showNodeName), [movies, rootName, showNodeName]);
  const rows = useMemo(() => movies.map((movie): ListRow => {
    const { title, year } = parseReleaseName(movie.title);
    return {
      id: movie.id, title: year ? `${title} (${year})` : title, fullName: movie.name,
      place: [showNodeName && movie.nodeName, rootName(movie), ...parentPath(movie.relPath)].filter(Boolean).join('/'),
      size: movie.size, time: Date.parse(movie.modTime), episodes: 0, thumbUrl: movie.thumbUrl, kind: 'video',
      progress: getProgressPercent(progressMap[movie.id]), file: movie,
    };
  }), [movies, rootName, showNodeName, progressMap]);
  const { sorted, order, setOrder } = useSorted(rows);
  const card = (movie: MediaItem) => ({ movie, pct: getProgressPercent(progressMap[movie.id]), showNodeName, onPlay, onDownload });

  const showByEpisode = new Map<string, Show>();
  for (const show of shows) {
    for (const season of show.seasons) {
      for (const episode of season.episodes) showByEpisode.set(episode.id, show);
    }
  }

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
          <div className="mb-4 flex items-baseline justify-between gap-3">
            <h2 className="text-lg font-semibold tracking-tight text-zinc-100">
              Continue Watching
            </h2>
            <span className="text-xs text-zinc-500">
              Saved on this device
            </span>
          </div>

          <div className="no-scrollbar -mx-4 flex gap-3 overflow-x-auto px-4 pb-2 sm:mx-0 sm:gap-4 sm:px-0">
            {continueItems.map(({ item, progress }) => {
              const pct = getProgressPercent(progress);
              const remaining = Math.max(0, progress.duration - progress.currentTime);
              const show = showByEpisode.get(item.id);
              const title = parseReleaseName(show ? show.title : item.title).title;
              const detail = show
                ? [
                    formatEpisodeCode(item.season, item.episode),
                    episodeTitle(item.title, item.season, item.episode),
                  ]
                    .filter(Boolean)
                    .join(' · ')
                : '';
              return (
                <article
                  key={item.id}
                  className="hairline-card group relative w-64 shrink-0 overflow-hidden rounded-2xl sm:w-72"
                >
                  <button
                    type="button"
                    onClick={() => onPlay(item)}
                    title={item.name}
                    className="block w-full text-left"
                  >
                    <div className="relative">
                      <MediaThumb
                        src={item.thumbUrl}
                        alt={show ? show.title : item.title}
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

                    <div className="p-2.5 sm:p-3.5">
                      <h3 className="truncate text-[13px] font-medium text-zinc-100">{title}</h3>
                      {detail && (
                        <p className="mt-0.5 truncate text-[11px] text-zinc-400">{detail}</p>
                      )}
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
                    className="absolute top-2.5 right-2.5 flex h-7 w-7 items-center justify-center rounded-full border border-white/15 bg-black/55 text-zinc-300 backdrop-blur-md transition-all hover:bg-black/80 hover:text-white focus:opacity-100 sm:opacity-0 sm:group-hover:opacity-100"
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
        <div className="mb-4 flex items-center justify-between gap-3">
          <div className="flex items-baseline gap-2.5">
            <h2 className="text-lg font-semibold tracking-tight text-zinc-100">Movies</h2>
            <span className="font-mono text-xs text-zinc-500">{movies.length}</span>
          </div>
          {movies.length > 0 && <LayoutSwitch available={layouts} layout={layout} onChange={setLayout} />}
        </div>

        {movies.length === 0 ? (
          <div className="flex flex-col items-center justify-center rounded-3xl border border-dashed border-white/[0.09] bg-[#111114]/50 px-6 py-20 text-center">
            <div className="mb-3 flex h-12 w-12 items-center justify-center rounded-2xl border border-white/[0.08] bg-white/[0.03] text-zinc-500">
              <Film className="h-5 w-5" strokeWidth={1.6} />
            </div>
            <p className="text-sm font-medium text-zinc-300">{firstRun ? 'Welcome to Relay' : 'No movies found'}</p>
            <p className="mt-1 text-xs text-zinc-500">
              {firstRun
                ? 'Add your media folders to start sharing.'
                : onAddFolders
                  ? 'Add video files to a shared folder and hit Refresh.'
                  : 'Videos shared by the host will show up here.'}
            </p>
            {onAddFolders && (
              <button type="button" onClick={onAddFolders} className="mt-5 inline-flex items-center gap-2 rounded-full bg-white px-4 py-2 text-xs font-semibold text-zinc-950 transition-colors hover:bg-zinc-200">
                <FolderPlus className="h-4 w-4" /> {firstRun ? 'Add media folders' : 'Add folders'}
              </button>
            )}
          </div>
        ) : layout === 'list' ? (
          <MediaList
            rows={sorted}
            columns={['size', 'time']}
            order={order}
            onOrder={setOrder}
            onOpen={(id) => {
              const movie = movies.find((m) => m.id === id);
              if (movie) onPlay(movie);
            }}
            onDownload={onDownload}
          />
        ) : layout === 'folders' ? (
          <FolderView page="movies" folders={folders} columns={[2, 3, 4]} noun={['video', 'videos']} renderItem={(movie) => <MovieCard key={movie.id} {...card(movie)} />} />
        ) : (
          <div className="relay-card-grid">
            {movies.map((movie) => <MovieCard key={movie.id} {...card(movie)} />)}
          </div>
        )}
      </section>

      {/* Other files */}
      {other.length > 0 && (
        <section>
          <h2>
            <button
              type="button"
              onClick={() => setShowOther((open) => !open)}
              aria-expanded={showOther}
              className="flex items-center gap-1.5 rounded-lg py-1 text-sm font-medium text-zinc-400 transition-colors hover:text-zinc-100"
            >
              <ChevronRight className={`h-4 w-4 transition-transform ${showOther ? 'rotate-90' : ''}`} />
              Other files ({other.length})
            </button>
          </h2>

          {showOther && (
            <div className="animate-fade-in mt-3 overflow-hidden rounded-2xl border border-white/[0.07] bg-[#111114]/80 divide-y divide-white/[0.05]">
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
                      <p title={file.name} className="truncate text-[13px] font-medium text-zinc-200">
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
                    onClick={(e) => {
                      e.preventDefault();
                      onDownload(file);
                    }}
                    aria-label={`Download ${file.name}`}
                    className="flex shrink-0 items-center gap-1.5 rounded-full border border-white/[0.08] bg-white/[0.04] px-3 py-1.5 text-xs font-medium text-zinc-200 transition-colors hover:border-white/[0.18] hover:bg-white/[0.1]"
                  >
                    <Download className="h-3.5 w-3.5" />
                    <span className="hidden sm:inline">Download</span>
                  </a>
                </div>
              ))}
            </div>
          )}
        </section>
      )}
    </div>
  );
}

interface MovieCardProps {
  movie: MediaItem;
  pct: number;
  showNodeName: boolean;
  onPlay: (item: MediaItem) => void;
  onDownload: (item: MediaItem) => void;
}

function MovieCard({ movie, pct, showNodeName, onPlay, onDownload }: MovieCardProps) {
  const { title, year, tags } = parseReleaseName(movie.title);
  const meta = [year, tags[0],formatBytes(movie.size)].filter(Boolean);
  return (
    <article
      className="hairline-card group relative flex min-w-0 flex-col overflow-hidden rounded-2xl"
    >
      <button
        type="button"
        onClick={() => onPlay(movie)}
        title={movie.name}
        className="flex flex-1 flex-col text-left"
      >
        <div className="relative w-full">
          <MediaThumb
            src={movie.thumbUrl}
            alt={movie.title}
            kind="video"
            imgClassName="group-hover:scale-[1.03]"
          />

          {/* Hover play overlay */}
          <div className="pointer-events-none absolute inset-0 flex items-center justify-center opacity-0 transition-opacity duration-200 group-hover:opacity-100">
            <span className="flex h-12 w-12 items-center justify-center rounded-full border border-white/25 bg-black/55 text-white shadow-2xl backdrop-blur-md">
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
        </div>

        <div className="w-full p-2.5 sm:p-3.5">
          <h3 className="line-clamp-2 text-[13px] leading-snug font-medium break-words text-zinc-100 transition-colors group-hover:text-white">
            {title}
          </h3>
          <p className="mt-1 text-[11px] text-zinc-500">{meta.join(' · ')}</p>
          {showNodeName && movie.nodeName && (
            <span className="mt-1.5 inline-block max-w-full truncate rounded-full border border-white/[0.08] bg-white/[0.04] px-2 py-0.5 text-[10px] text-zinc-400">{movie.nodeName}</span>
          )}
        </div>
      </button>

      <a
        href={movie.downloadUrl}
        download={movie.name}
        onClick={(e) => {
          e.preventDefault();
          onDownload(movie);
        }}
        title={`Download ${movie.name}`}
        aria-label={`Download ${movie.name}`}
        className="absolute top-2 right-2 flex h-8 w-8 items-center justify-center rounded-full border border-white/15 bg-black/55 text-zinc-200 backdrop-blur-md transition-colors hover:bg-black/80 hover:text-white"
      >
        <Download className="h-3.5 w-3.5" strokeWidth={1.8} />
      </a>
    </article>
  );
}
