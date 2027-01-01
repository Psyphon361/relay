import { useEffect, useMemo, useState } from 'react';
import { createPortal } from 'react-dom';
import { Download, FolderPlus, Play, Tv, X } from 'lucide-react';
import { parentPath, type RootName } from '../lib/folders.ts';
import { getProgressPercent } from '../lib/progress.ts';
import { useScrollLock } from '../lib/scrollLock.ts';
import { episodeTitle, parseReleaseName } from '../lib/titles.ts';
import { formatBytes, formatDuration, formatEpisodeCode, normalizeExt } from '../lib/utils.ts';
import type { MediaItem, PlaybackProgress, Show } from '../types.ts';
import { LayoutSwitch, useLayout } from './LayoutSwitch.tsx';
import { MediaList, useSorted, type ListRow } from './MediaList.tsx';
import { MediaThumb } from './MediaThumb.tsx';

// Shows are already arranged by season, so they have no folder layout.
const layouts = ['grid', 'list'] as const;

interface ShowsViewProps {
  rootName: RootName;
  showNodeName: boolean;
  shows: Show[];
  progressMap: Record<string, PlaybackProgress>;
  onPlay: (item: MediaItem) => void;
  selectedShowId: string | null;
  onSelectShow: (showId: string | null) => void;
  onDownload: (item: MediaItem) => void;
  onAddFolders?: () => void;
  firstRun?: boolean;
}

export function ShowsView({
  rootName,
  showNodeName,
  shows,
  progressMap,
  onPlay,
  selectedShowId,
  onSelectShow,
  onDownload,
  onAddFolders,
  firstRun,
}: ShowsViewProps) {
  const [layout, setLayout] = useLayout('shows', layouts);
  const rows = useMemo(() => shows.map((show): ListRow => {
    const { title, year } = parseReleaseName(show.title);
    return {
      id: show.id, title: year ? `${title} (${year})` : title, fullName: show.title,
      place: [showNodeName && show.nodeName, rootName(show), ...parentPath(show.relPath)].filter(Boolean).join('/'),
      size: 0, time: NaN, episodes: show.episodeCount, thumbUrl: show.thumbUrl, kind: 'show',
    };
  }), [shows, rootName, showNodeName]);
  const { sorted, order, setOrder } = useSorted(rows);
  const selectedShow = shows.find((s) => s.id === selectedShowId) ?? null;
  const drawerOpen = selectedShow !== null;
  useScrollLock(drawerOpen);

  // Hand focus back to whatever opened the drawer.
  useEffect(() => {
    if (!drawerOpen) return;
    const previousFocus = document.activeElement;
    return () => {
      if (previousFocus instanceof HTMLElement) previousFocus.focus();
    };
  }, [drawerOpen]);
  const selectedTitle = selectedShow ? parseReleaseName(selectedShow.title).title : '';
  const [activeSeason, setActiveSeason] = useState<number>(0);

  useEffect(() => {
    if (selectedShow && selectedShow.seasons.length > 0) {
      setActiveSeason(selectedShow.seasons[0].season);
    }
  }, [selectedShow?.id]);

  useEffect(() => {
    if (!selectedShow) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onSelectShow(null);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [selectedShow, onSelectShow]);

  const currentSeasonObj =
    selectedShow?.seasons.find((s) => s.season === activeSeason) ??
    selectedShow?.seasons[0] ??
    null;

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between gap-3">
        <div className="flex items-baseline gap-2.5">
          <h2 className="text-lg font-semibold tracking-tight text-zinc-100">Shows</h2>
          <span className="font-mono text-xs text-zinc-500">{shows.length}</span>
        </div>
        {shows.length > 0 && <LayoutSwitch available={layouts} layout={layout} onChange={setLayout} />}
      </div>

      {shows.length === 0 ? (
        <div className="flex flex-col items-center justify-center rounded-3xl border border-dashed border-white/[0.09] bg-[#111114]/50 px-6 py-20 text-center">
          <div className="mb-3 flex h-12 w-12 items-center justify-center rounded-2xl border border-white/[0.08] bg-white/[0.03] text-zinc-500">
            <Tv className="h-5 w-5" strokeWidth={1.6} />
          </div>
          <p className="text-sm font-medium text-zinc-300">{firstRun ? 'Welcome to Relay' : 'No shows found'}</p>
          <p className="mt-1 text-xs text-zinc-500">
            {firstRun
              ? 'Add your media folders to start sharing.'
              : onAddFolders
                ? 'Add TV episodes to a shared folder and hit Refresh.'
                : 'Shows shared by the host will show up here.'}
          </p>
          {onAddFolders && (
            <button type="button" onClick={onAddFolders} className="mt-5 inline-flex items-center gap-2 rounded-full bg-white px-4 py-2 text-xs font-semibold text-zinc-950 transition-colors hover:bg-zinc-200">
              <FolderPlus className="h-4 w-4" /> {firstRun ? 'Add media folders' : 'Add folders'}
            </button>
          )}
        </div>
      ) : layout === 'list' ? (
        <MediaList rows={sorted} columns={['episodes']} order={order} onOrder={setOrder} onOpen={onSelectShow} />
      ) : (
        <div className="relay-card-grid">
          {shows.map((show) => {
            const { title, year } = parseReleaseName(show.title);
            const meta = [
              year,
              `${show.seasons.length} ${show.seasons.length === 1 ? 'season' : 'seasons'}`,
            ].filter(Boolean);
            return (
              <button
                key={show.id}
                type="button"
                onClick={() => onSelectShow(show.id)}
                title={show.title}
                className="hairline-card group flex min-w-0 flex-col overflow-hidden rounded-2xl text-left"
              >
                <div className="relative w-full">
                  <MediaThumb
                    src={show.thumbUrl}
                    alt={show.title}
                    kind="show"
                    imgClassName="group-hover:scale-[1.03]"
                  />
                  <div className="absolute right-2 bottom-2 rounded-full border border-white/15 bg-black/55 px-2.5 py-0.5 font-mono text-[10px] font-medium text-zinc-200 backdrop-blur-md">
                    {show.episodeCount} ep{show.episodeCount === 1 ? '' : 's'}
                  </div>
                </div>

                <div className="w-full p-2.5 sm:p-3.5">
                  <h3 className="line-clamp-2 text-[13px] leading-snug font-medium break-words text-zinc-100 transition-colors group-hover:text-white">
                    {title}
                  </h3>
                  <p className="mt-1 text-[11px] text-zinc-500">{meta.join(' · ')}</p>
                  {showNodeName && show.nodeName && (
                    <span className="mt-1.5 inline-block max-w-full truncate rounded-full border border-white/[0.08] bg-white/[0.04] px-2 py-0.5 text-[10px] text-zinc-400">{show.nodeName}</span>
                  )}
                </div>
              </button>
            );
          })}
        </div>
      )}

      {/* Season / Episode Detail Drawer */}
      {selectedShow &&
        createPortal(
          <div
            className="fixed inset-0 z-50 flex justify-end"
            role="dialog"
            aria-modal="true"
            aria-label={selectedTitle}
          >
            <div
              onClick={() => onSelectShow(null)}
              className="animate-fade-in absolute inset-0 bg-black/70 backdrop-blur-sm"
            />

            <aside className="animate-slide-in-right relative flex h-full w-full max-w-2xl flex-col border-l border-white/[0.09] bg-[#0c0c0f]/95 shadow-2xl backdrop-blur-2xl">
              {/* Drawer Header */}
              <div className="relative shrink-0 border-b border-white/[0.07]">
                <div className="relative h-[clamp(10rem,34vh,18rem)] w-full overflow-hidden">
                  <MediaThumb
                    src={selectedShow.thumbUrl}
                    alt={selectedShow.title}
                    kind="show"
                    aspectClass="h-full w-full"
                  />
                  <div className="absolute inset-0 bg-gradient-to-t from-[#0c0c0f] via-[#0c0c0f]/35 to-transparent" />

                  <button
                    type="button"
                    onClick={() => onSelectShow(null)}
                    aria-label="Close"
                    className="absolute top-4 right-4 flex h-9 w-9 items-center justify-center rounded-full border border-white/15 bg-black/50 text-zinc-200 backdrop-blur-md transition-colors hover:bg-black/80 hover:text-white"
                  >
                    <X className="h-4 w-4" />
                  </button>

                  <div className="absolute inset-x-0 bottom-0 p-5 sm:p-6">
                    <h2
                      title={selectedShow.title}
                      className="line-clamp-2 text-xl font-semibold tracking-tight break-words text-white drop-shadow-lg sm:text-2xl"
                    >
                      {selectedTitle}
                    </h2>
                    <p className="mt-1 text-xs text-zinc-300 drop-shadow">
                      {selectedShow.seasons.length}{' '}
                      {selectedShow.seasons.length === 1 ? 'Season' : 'Seasons'} ·{' '}
                      {selectedShow.episodeCount}{' '}
                      {selectedShow.episodeCount === 1 ? 'Episode' : 'Episodes'}
                    </p>
                  </div>
                </div>

                {/* Season selector pills */}
                {selectedShow.seasons.length > 0 && (
                  <div className="no-scrollbar flex items-center gap-1.5 overflow-x-auto px-5 pb-4 sm:px-6">
                    {selectedShow.seasons.map((season) => {
                      const active = currentSeasonObj?.season === season.season;
                      return (
                        <button
                          key={season.season}
                          type="button"
                          onClick={() => setActiveSeason(season.season)}
                          className={`shrink-0 rounded-full border px-3.5 py-1.5 text-xs font-medium transition-all ${
                            active
                              ? 'border-white/20 bg-white/[0.14] text-white'
                              : 'border-white/[0.07] bg-white/[0.03] text-zinc-400 hover:border-white/[0.14] hover:text-zinc-200'
                          }`}
                        >
                          {season.label || `Season ${season.season}`}
                          <span className="ml-1.5 font-mono text-[10px] text-zinc-500">
                            {season.episodes.length}
                          </span>
                        </button>
                      );
                    })}
                  </div>
                )}
              </div>

              {/* Episode list */}
              <div className="flex-1 overflow-y-auto p-3 sm:p-6">
                <div className="space-y-2.5">
                  {currentSeasonObj?.episodes.map((ep) => {
                    const prog = progressMap[ep.id];
                    const pct = getProgressPercent(prog);
                    const code = formatEpisodeCode(ep.season, ep.episode);
                    const title = episodeTitle(ep.title, ep.season, ep.episode);

                    return (
                      <div
                        key={ep.id}
                        className="hairline-card group flex items-center gap-2.5 rounded-2xl p-2 sm:gap-3.5 sm:p-2.5"
                      >
                        <button
                          type="button"
                          onClick={() => onPlay(ep)}
                          aria-label={`Play ${title}`}
                          className="relative aspect-video w-24 shrink-0 overflow-hidden rounded-xl sm:w-36"
                        >
                          <MediaThumb
                            src={ep.thumbUrl}
                            alt={title}
                            kind="video"
                            aspectClass="h-full w-full"
                            compact
                          />
                          <div className="absolute inset-0 flex items-center justify-center bg-black/30 opacity-0 transition-opacity group-hover:opacity-100">
                            <span className="flex h-8 w-8 items-center justify-center rounded-full border border-white/25 bg-black/60 text-white backdrop-blur-sm">
                              <Play className="ml-0.5 h-3.5 w-3.5 fill-white" />
                            </span>
                          </div>
                          {pct > 0 && (
                            <div className="absolute inset-x-0 bottom-0 h-1 bg-white/20">
                              <div
                                className="h-full bg-sky-400"
                                style={{ width: `${pct}%` }}
                              />
                            </div>
                          )}
                        </button>

                        <button
                          type="button"
                          onClick={() => onPlay(ep)}
                          title={ep.name}
                          className="min-w-0 flex-1 text-left"
                        >
                          {code && (
                            <span className="font-mono text-[10px] font-medium text-sky-300">
                              {code}
                            </span>
                          )}
                          <h3 className="line-clamp-2 text-[13px] leading-snug font-medium break-words text-zinc-100 group-hover:text-white">
                            {title}
                          </h3>
                          <div className="mt-1 flex flex-wrap items-center gap-x-2 text-[11px] text-zinc-500">
                            <span className="font-mono">{formatBytes(ep.size)}</span>
                            <span className="hidden font-mono sm:inline">{normalizeExt(ep.ext)}</span>
                            {prog && prog.duration > 0 && (
                              <span className="text-sky-400">
                                Resume {formatDuration(prog.currentTime)}
                              </span>
                            )}
                          </div>
                        </button>

                        <a
                          href={ep.downloadUrl}
                          download={ep.name}
                          onClick={(e) => {
                            e.preventDefault();
                            onDownload(ep);
                          }}
                          title={`Download ${ep.name}`}
                          aria-label={`Download ${ep.name}`}
                          className="flex h-8 w-8 shrink-0 items-center justify-center rounded-xl border border-white/[0.07] bg-white/[0.03] text-zinc-400 transition-colors hover:border-white/[0.16] hover:bg-white/[0.1] hover:text-white"
                        >
                          <Download className="h-3.5 w-3.5" strokeWidth={1.8} />
                        </a>
                      </div>
                    );
                  })}
                </div>
              </div>
            </aside>
          </div>,
          document.body,
        )}
    </div>
  );
}
