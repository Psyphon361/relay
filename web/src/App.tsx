import { useCallback, useEffect, useMemo, useState } from 'react';
import { AlertCircle, CheckCircle2, Loader2 } from 'lucide-react';
import {
  ApiError,
  fetchInfo,
  fetchLibrary,
  logout,
  refreshLibrary,
} from './lib/api.ts';
import { clearProgress, getAllProgress } from './lib/progress.ts';
import { formatRelativeTime } from './lib/utils.ts';
import type {
  InfoResponse,
  LibraryResponse,
  MediaItem,
  PlaybackProgress,
  Show,
  TabId,
} from './types.ts';
import { DropView } from './components/DropView.tsx';
import { MoviesView } from './components/MoviesView.tsx';
import { PhotosView } from './components/PhotosView.tsx';
import { PinScreen } from './components/PinScreen.tsx';
import { SearchModal } from './components/SearchModal.tsx';
import { ShareModal } from './components/ShareModal.tsx';
import { ShowsView } from './components/ShowsView.tsx';
import { TopNav } from './components/TopNav.tsx';
import { VideoPlayerModal } from './components/VideoPlayerModal.tsx';

interface ToastState {
  kind: 'ok' | 'error';
  message: string;
}

export default function App() {
  const [info, setInfo] = useState<InfoResponse | null>(null);
  const [library, setLibrary] = useState<LibraryResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);

  const [activeTab, setActiveTab] = useState<TabId>('movies');
  const [isRefreshing, setIsRefreshing] = useState(false);

  const [playingItem, setPlayingItem] = useState<MediaItem | null>(null);
  const [selectedShowId, setSelectedShowId] = useState<string | null>(null);
  const [pendingPhotoId, setPendingPhotoId] = useState<string | null>(null);
  const [showShare, setShowShare] = useState(false);
  const [showSearch, setShowSearch] = useState(false);

  const [progressMap, setProgressMap] = useState<Record<string, PlaybackProgress>>(() =>
    getAllProgress(),
  );
  const [toast, setToast] = useState<ToastState | null>(null);

  const showToast = useCallback((kind: 'ok' | 'error', message: string) => {
    setToast({ kind, message });
    window.setTimeout(() => {
      setToast((prev) => (prev?.message === message ? null : prev));
    }, 2800);
  }, []);

  const syncProgress = useCallback(() => {
    setProgressMap(getAllProgress());
  }, []);

  const loadLibraryData = useCallback(async () => {
    try {
      const lib = await fetchLibrary();
      setLibrary(lib);
      setLoadError(null);
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        setInfo((prev) => (prev ? { ...prev, authenticated: false } : prev));
        setLibrary(null);
        return;
      }
      setLoadError(err instanceof Error ? err.message : 'Failed to load library');
    }
  }, []);

  const bootstrap = useCallback(async () => {
    setLoading(true);
    setLoadError(null);
    try {
      const infoData = await fetchInfo();
      setInfo(infoData);
      document.title = infoData.nodeName ? `Relay · ${infoData.nodeName}` : 'Relay';
      if (!infoData.authRequired || infoData.authenticated) {
        await loadLibraryData();
      }
    } catch (err) {
      setLoadError(
        err instanceof Error ? err.message : 'Unable to connect to Relay server',
      );
    } finally {
      setLoading(false);
    }
  }, [loadLibraryData]);

  useEffect(() => {
    void bootstrap();
  }, [bootstrap]);

  // Keep activeTab valid if Drop is disabled
  useEffect(() => {
    if (info && (info.readOnly || !info.uploadEnabled) && activeTab === 'drop') {
      setActiveTab('movies');
    }
  }, [info, activeTab]);

  // Global keyboard shortcuts: ⌘K / Ctrl+K and /
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!library) return;
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setShowSearch((prev) => !prev);
        return;
      }
      if (e.key === '/' && !showSearch && !playingItem && !showShare) {
        const target = e.target as HTMLElement | null;
        if (
          target &&
          (target.tagName === 'INPUT' ||
            target.tagName === 'TEXTAREA' ||
            target.isContentEditable)
        ) {
          return;
        }
        e.preventDefault();
        setShowSearch(true);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [library, showSearch, playingItem, showShare]);

  const handleRefresh = useCallback(async () => {
    if (isRefreshing) return;
    setIsRefreshing(true);
    try {
      await refreshLibrary();
      await loadLibraryData();
      showToast('ok', 'Library refreshed');
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        setInfo((prev) => (prev ? { ...prev, authenticated: false } : prev));
        setLibrary(null);
      } else {
        showToast('error', 'Failed to refresh library');
      }
    } finally {
      setIsRefreshing(false);
    }
  }, [isRefreshing, loadLibraryData, showToast]);

  const handleUnlocked = useCallback(async () => {
    setInfo((prev) => (prev ? { ...prev, authenticated: true } : prev));
    await loadLibraryData();
  }, [loadLibraryData]);

  const handleLogout = useCallback(async () => {
    await logout();
    setLibrary(null);
    setPlayingItem(null);
    setSelectedShowId(null);
    setShowSearch(false);
    setShowShare(false);
    setInfo((prev) => (prev ? { ...prev, authenticated: false } : prev));
  }, []);

  const handleClearProgress = useCallback(
    (itemId: string) => {
      clearProgress(itemId);
      syncProgress();
    },
    [syncProgress],
  );

  const handleOpenShowFromSearch = useCallback((show: Show) => {
    setActiveTab('shows');
    setSelectedShowId(show.id);
  }, []);

  const handleOpenPhotoFromSearch = useCallback((item: MediaItem) => {
    setActiveTab('photos');
    setPendingPhotoId(item.id);
  }, []);

  const allPlayableItems = useMemo<MediaItem[]>(() => {
    if (!library) return [];
    const items: MediaItem[] = [...library.movies];
    for (const show of library.shows) {
      for (const season of show.seasons) {
        items.push(...season.episodes);
      }
    }
    return items;
  }, [library]);

  if (loading) {
    return (
      <main className="relay-canvas flex min-h-screen flex-col items-center justify-center gap-3 text-zinc-400">
        <Loader2 className="h-5 w-5 animate-spin text-sky-400" />
        <span className="text-xs tracking-wide text-zinc-500">Connecting to Relay…</span>
      </main>
    );
  }

  if (!info && loadError) {
    return (
      <main className="relay-canvas flex min-h-screen items-center justify-center px-4">
        <div className="w-full max-w-sm rounded-3xl border border-white/[0.09] bg-[#111114] p-7 text-center shadow-2xl">
          <div className="mx-auto mb-3 flex h-11 w-11 items-center justify-center rounded-2xl border border-rose-500/25 bg-rose-500/10 text-rose-400">
            <AlertCircle className="h-5 w-5" />
          </div>
          <h1 className="text-base font-semibold text-zinc-100">Unable to reach Relay</h1>
          <p className="mt-1.5 text-xs text-zinc-500">{loadError}</p>
          <button
            type="button"
            onClick={() => void bootstrap()}
            className="mt-5 rounded-full bg-white px-5 py-2 text-xs font-semibold text-zinc-950 transition-colors hover:bg-zinc-200"
          >
            Retry
          </button>
        </div>
      </main>
    );
  }

  if (!info) return null;

  if (info.authRequired && !info.authenticated) {
    return <PinScreen nodeName={info.nodeName} onUnlocked={() => void handleUnlocked()} />;
  }

  const counts = {
    movies: library?.movies.length ?? 0,
    shows: library?.shows.length ?? 0,
    photos: library?.photos.length ?? 0,
  };

  return (
    <div className="relay-canvas flex min-h-screen flex-col">
      <TopNav
        info={info}
        activeTab={activeTab}
        onTabChange={setActiveTab}
        onOpenSearch={() => setShowSearch(true)}
        onRefresh={() => void handleRefresh()}
        isRefreshing={isRefreshing}
        onOpenShare={() => setShowShare(true)}
        onLogout={info.authRequired ? () => void handleLogout() : undefined}
        counts={counts}
      />

      <main className="mx-auto w-full max-w-7xl flex-1 px-4 py-6 sm:px-6 sm:py-8">
        {loadError && !library ? (
          <div className="flex flex-col items-center justify-center rounded-3xl border border-rose-500/20 bg-rose-500/[0.06] px-6 py-16 text-center">
            <AlertCircle className="mb-3 h-6 w-6 text-rose-400" />
            <p className="text-sm font-medium text-rose-100">{loadError}</p>
            <button
              type="button"
              onClick={() => void loadLibraryData()}
              className="mt-4 rounded-full border border-white/15 bg-white/10 px-4 py-1.5 text-xs font-medium text-white hover:bg-white/20"
            >
              Try again
            </button>
          </div>
        ) : !library ? (
          <div className="flex items-center justify-center py-24 text-zinc-500">
            <Loader2 className="mr-2 h-4 w-4 animate-spin text-sky-400" />
            <span className="text-xs">Loading library…</span>
          </div>
        ) : (
          <div className="animate-fade-in">
            {activeTab === 'movies' && (
              <MoviesView
                movies={library.movies}
                other={library.other}
                progressMap={progressMap}
                onPlay={setPlayingItem}
                onClearProgress={handleClearProgress}
                allPlayableItems={allPlayableItems}
              />
            )}

            {activeTab === 'shows' && (
              <ShowsView
                shows={library.shows}
                progressMap={progressMap}
                onPlay={setPlayingItem}
                selectedShowId={selectedShowId}
                onSelectShow={setSelectedShowId}
              />
            )}

            {activeTab === 'photos' && (
              <PhotosView
                photos={library.photos}
                albums={library.photoAlbums}
                initialPhotoId={pendingPhotoId}
                onClearInitialPhoto={() => setPendingPhotoId(null)}
              />
            )}

            {activeTab === 'drop' && !info.readOnly && info.uploadEnabled && (
              <DropView
                onUploadComplete={() => {
                  showToast('ok', 'Upload complete — refreshing library');
                  void handleRefresh();
                }}
              />
            )}
          </div>
        )}
      </main>

      {/* Subtle footer */}
      <footer className="border-t border-white/[0.05] px-4 py-4 text-center sm:px-6">
        <div className="mx-auto flex max-w-7xl flex-wrap items-center justify-between gap-2 text-[11px] text-zinc-600">
          <span>
            Relay · <span className="text-zinc-500">{info.nodeName}</span>
          </span>
          {library?.scannedAt && (
            <span className="font-mono">
              Scanned {formatRelativeTime(library.scannedAt)}
            </span>
          )}
        </div>
      </footer>

      {/* Video Player Modal */}
      {playingItem && (
        <VideoPlayerModal
          item={playingItem}
          onClose={() => setPlayingItem(null)}
          onProgressSaved={syncProgress}
        />
      )}

      {/* Share Modal */}
      {showShare && (
        <ShareModal info={info} onClose={() => setShowShare(false)} />
      )}

      {/* Global Search Modal */}
      {showSearch && library && (
        <SearchModal
          library={library}
          onClose={() => setShowSearch(false)}
          onPlayVideo={setPlayingItem}
          onOpenShow={handleOpenShowFromSearch}
          onOpenPhoto={handleOpenPhotoFromSearch}
        />
      )}

      {/* Toast Notification */}
      {toast && (
        <div
          role="status"
          className="animate-scale-in fixed right-4 bottom-4 z-[60] flex items-center gap-2 rounded-full border border-white/[0.12] bg-[#141418]/95 px-4 py-2 text-xs font-medium shadow-2xl backdrop-blur-xl sm:right-6 sm:bottom-6"
        >
          {toast.kind === 'ok' ? (
            <CheckCircle2 className="h-3.5 w-3.5 text-emerald-400" />
          ) : (
            <AlertCircle className="h-3.5 w-3.5 text-rose-400" />
          )}
          <span className="text-zinc-100">{toast.message}</span>
        </div>
      )}
    </div>
  );
}
