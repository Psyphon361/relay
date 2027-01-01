import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { AlertCircle, CheckCircle2, FolderPlus, Loader2 } from 'lucide-react';
import {
  ApiError,
  checkMedia,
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
  NodeSummary,
  PlaybackProgress,
  Show,
  TabId,
} from './types.ts';
import { DropView } from './components/DropView.tsx';
import { rootNamer } from './lib/folders.ts';
import { uploads } from './lib/uploads.ts';
import { MoviesView } from './components/MoviesView.tsx';
import { PhotosView } from './components/PhotosView.tsx';
import { PinScreen } from './components/PinScreen.tsx';
import { SearchModal } from './components/SearchModal.tsx';
import { SettingsModal } from './components/SettingsModal.tsx';
import { ShareModal } from './components/ShareModal.tsx';
import { ShowsView } from './components/ShowsView.tsx';
import { TopNav } from './components/TopNav.tsx';
import { VideoPlayerModal } from './components/VideoPlayerModal.tsx';

const LIBRARY_POLL_MS = 30_000;

interface ToastState {
  kind: 'ok' | 'error';
  message: string;
}

type SettingsTab = 'folders' | 'general' | 'devices';

// Settings lives on its own port, which serves no library. The hash carries the
// section across.
const settingsHash = /^#settings-(folders|general|devices)$/;
const isSettingsPage = (info: InfoResponse | null) => info?.isLocalHost === true && !info.settingsPort;

export default function App() {
  const [info, setInfo] = useState<InfoResponse | null>(null);
  const [library, setLibrary] = useState<LibraryResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);

  const [activeTab, setActiveTab] = useState<TabId>('movies');
  const [isRefreshing, setIsRefreshing] = useState(false);
  const [deviceFilter, setDeviceFilter] = useState('');
  const libraryRequest = useRef(0);
  const offlineRetry = useRef<number | undefined>(undefined);
  const pendingFetches = useRef(0);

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

  const clearSession = useCallback(() => {
    libraryRequest.current++;
    window.clearTimeout(offlineRetry.current);
    offlineRetry.current = undefined;
    setLibrary(null);
    setDeviceFilter('');
    setPlayingItem(null);
    setSelectedShowId(null);
    setPendingPhotoId(null);
    setShowSearch(false);
    setShowShare(false);
    // A 401 means a PIN is now required, even if the last info response said otherwise.
    setInfo((prev) => (prev ? { ...prev, authRequired: true, authenticated: false } : prev));
  }, []);

  // A background fetch is silent: it keeps what is on screen if it fails.
  const loadLibraryData = useCallback(async (isRetry = false, background = false) => {
    const request = ++libraryRequest.current;
    if (!background) {
      window.clearTimeout(offlineRetry.current);
      offlineRetry.current = undefined;
      setLoadError(null);
    }
    pendingFetches.current++;
    try {
      const lib = await fetchLibrary();
      if (request !== libraryRequest.current) return;
      setLibrary(lib);
      setDeviceFilter((prev) =>
        (lib.nodes?.length ?? 0) > 1 && lib.nodes?.some((node) => node.id === prev) ? prev : '',
      );
      setSelectedShowId((prev) => lib.shows.some((show) => show.id === prev) ? prev : null);
      setLoadError(null);
      // The server checks an offline device in the background, so look once more shortly after.
      if (!isRetry && !background && lib.nodes?.some((node) => !node.online)) {
        offlineRetry.current = window.setTimeout(() => {
          offlineRetry.current = undefined;
          void loadLibraryData(true);
        }, 4000);
      }
    } catch (err) {
      if (request !== libraryRequest.current) return;
      if (err instanceof ApiError && err.status === 401) {
        clearSession();
        return;
      }
      if (!background) setLoadError(err instanceof Error ? err.message : 'Failed to load library');
    } finally {
      pendingFetches.current--;
    }
  }, [clearSession]);

  useEffect(() => () => window.clearTimeout(offlineRetry.current), []);

  // Pick up files added or removed while the page is open.
  const hasLibrary = library !== null;
  useEffect(() => {
    if (!hasLibrary) return;
    const refetch = () => {
      if (document.visibilityState !== 'visible') return;
      if (pendingFetches.current > 0 || offlineRetry.current !== undefined) return;
      void loadLibraryData(false, true);
    };
    const timer = window.setInterval(refetch, LIBRARY_POLL_MS);
    window.addEventListener('focus', refetch);
    document.addEventListener('visibilitychange', refetch);
    return () => {
      window.clearInterval(timer);
      window.removeEventListener('focus', refetch);
      document.removeEventListener('visibilitychange', refetch);
    };
  }, [hasLibrary, loadLibraryData]);

  const reloadInfo = useCallback(async () => {
    const infoData = await fetchInfo();
    setInfo(infoData);
    document.title = infoData.nodeName ? `Relay · ${infoData.nodeName}` : 'Relay';
    if (isSettingsPage(infoData)) return;
    if (!infoData.authRequired || infoData.authenticated) {
      // Not awaited: an offline peer makes this slow, and it handles its own errors.
      void loadLibraryData();
    } else {
      clearSession();
    }
  }, [clearSession, loadLibraryData]);

  // The host's addresses change with its network, so look again before showing them.
  useEffect(() => {
    if (!showShare) return;
    let current = true;
    fetchInfo()
      .then((infoData) => { if (current) setInfo(infoData); })
      .catch(() => { /* Keep showing the last known addresses. */ });
    return () => { current = false; };
  }, [showShare]);

  const bootstrap = useCallback(async () => {
    setLoading(true);
    setLoadError(null);
    try {
      await reloadInfo();
    } catch (err) {
      setLoadError(
        err instanceof Error ? err.message : 'Unable to connect to Relay server',
      );
    } finally {
      setLoading(false);
    }
  }, [reloadInfo]);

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
      if (!library || playingItem || showShare) return;
      if (!showSearch && document.querySelector('[aria-modal="true"]')) return;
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
        clearSession();
      } else {
        showToast('error', 'Failed to refresh library');
      }
    } finally {
      setIsRefreshing(false);
    }
  }, [isRefreshing, loadLibraryData, showToast, clearSession]);

  // Uploads run whichever view is open, and unfinished ones start again here.
  const nodeId = info?.nodeId;
  const mayUpload = hasLibrary && info !== null && !info.readOnly && info.uploadEnabled;
  const uploadParallel = info?.uploadParallel;
  useEffect(() => {
    if (mayUpload && nodeId) void uploads.start(nodeId, uploadParallel);
  }, [mayUpload, nodeId, uploadParallel]);
  useEffect(() => {
    uploads.onIdle = (saved) => {
      showToast('ok', saved === 1 ? '1 file uploaded' : `${saved} files uploaded`);
      void refreshLibrary().then(() => loadLibraryData(false, true)).catch(() => { /* The next refresh picks them up. */ });
    };
    return () => { uploads.onIdle = undefined; };
  }, [showToast, loadLibraryData]);

  const handleFileGone = useCallback(async () => {
    showToast('error', 'This file is no longer available');
    try {
      await refreshLibrary();
    } catch {
      // The fetch below still picks up whatever the server knows.
    }
    await loadLibraryData();
  }, [showToast, loadLibraryData]);

  const handleDownload = useCallback(
    async (item: MediaItem) => {
      // Checked first, so a failure never saves or opens an error page.
      const state = await checkMedia(item.downloadUrl);
      if (state === 'ok') {
        const link = document.createElement('a');
        link.href = item.downloadUrl;
        link.download = item.name;
        link.click();
      } else if (state === 'gone') {
        void handleFileGone();
      } else {
        showToast('error', 'Could not reach this file. Try again.');
        void loadLibraryData();
      }
    },
    [handleFileGone, showToast, loadLibraryData],
  );

  const handleUnlocked = useCallback(async () => {
    setInfo((prev) => (prev ? { ...prev, authenticated: true } : prev));
    if (!isSettingsPage(info)) await loadLibraryData();
  }, [info, loadLibraryData]);

  const handleLogout = useCallback(async () => {
    await logout();
    // On a shared device, the next person must not find these files.
    uploads.reset();
    clearSession();
  }, [clearSession]);

  const handleClearProgress = useCallback(
    (itemId: string) => {
      clearProgress(itemId);
      syncProgress();
    },
    [syncProgress],
  );

  const handleOpenShowFromSearch = useCallback((show: Show) => {
    setDeviceFilter((prev) => !prev || prev === show.nodeId ? prev : '');
    setActiveTab('shows');
    setSelectedShowId(show.id);
  }, []);

  const handleOpenPhotoFromSearch = useCallback((item: MediaItem) => {
    setDeviceFilter((prev) => !prev || prev === item.nodeId ? prev : '');
    setActiveTab('photos');
    setPendingPhotoId(item.id);
  }, []);

  const nodes: NodeSummary[] = library?.nodes ?? [];
  const multiNode = nodes.length > 1;
  const showNodeName = !deviceFilter && nodes.filter((node) => node.online).length > 1;
  const openSettings = (tab: SettingsTab) => {
    if (info?.settingsPort) window.location.assign(`http://${window.location.hostname}:${info.settingsPort}/#settings-${tab}`);
  };
  // Go back to the library's own address, where watch progress is stored.
  const closeSettings = (serverStopped: boolean) => {
    if (info && !serverStopped) window.location.assign(`http://${window.location.hostname}:${info.port}/`);
    else {
      setInfo(null);
      setLoadError('Relay was stopped. Start it again to continue.');
    }
  };
  const addFolders = info?.isLocalHost === true ? () => openSettings('folders') : undefined;
  const filteredLibrary = useMemo(() => {
    if (!library) return null;
    const matchesDevice = (entry: { nodeId?: string }) =>
      !deviceFilter || (entry.nodeId || library.nodeId) === deviceFilter;
    const withNode = <T extends { nodeId?: string; nodeName?: string },>(entry: T) => ({
      ...entry,
      nodeId: entry.nodeId || library.nodeId,
      nodeName: entry.nodeName || library.nodes?.find((node) => node.id === (entry.nodeId || library.nodeId))?.name
        || ((entry.nodeId || library.nodeId) === library.nodeId ? library.nodeName : entry.nodeId),
    });
    return {
      movies: library.movies.filter(matchesDevice).map(withNode),
      other: library.other.filter(matchesDevice).map(withNode),
      shows: library.shows.filter(matchesDevice).map((show) => ({
        ...withNode(show),
        seasons: show.seasons.map((season) => ({
          ...season,
          episodes: season.episodes.map(withNode),
        })),
      })),
      photos: library.photos.filter(matchesDevice).map(withNode),
      photoAlbums: library.photoAlbums.filter(matchesDevice).map(withNode),
    };
  }, [library, deviceFilter]);

  const roots = info?.roots;
  const rootName = useMemo(() => rootNamer(nodeId ?? '', roots ?? [], library?.photoAlbums ?? []), [nodeId, roots, library]);

  const allPlayableItems = useMemo<MediaItem[]>(() => {
    if (!filteredLibrary) return [];
    const items: MediaItem[] = [...filteredLibrary.movies];
    for (const show of filteredLibrary.shows) {
      for (const season of show.seasons) {
        items.push(...season.episodes);
      }
    }
    return items;
  }, [filteredLibrary]);

  const selectDevice = (id: string) => {
    setDeviceFilter(id);
    setSelectedShowId(null);
    setPendingPhotoId(null);
  };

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

  if (isSettingsPage(info)) {
    return (
      <div className="relay-canvas min-h-screen">
        <SettingsModal
          info={info}
          initialTab={settingsHash.exec(window.location.hash)?.[1] as SettingsTab | undefined}
          onClose={closeSettings}
          onChanged={reloadInfo}
        />
      </div>
    );
  }

  const counts = {
    movies: filteredLibrary?.movies.length ?? 0,
    shows: filteredLibrary?.shows.length ?? 0,
    photos: filteredLibrary?.photos.length ?? 0,
  };
  const firstRun = info.isLocalHost === true && !info.roots?.length;
  // An empty tab carries the welcome itself, so the banner only covers tabs that have content.
  const showWelcomeBanner =
    firstRun && !!filteredLibrary && (activeTab === 'drop' || counts[activeTab] > 0);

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
        onOpenSettings={() => openSettings('general')}
        onLogout={info.authRequired ? () => void handleLogout() : undefined}
        counts={counts}
      />

      <main className="mx-auto w-full max-w-7xl flex-1 px-4 py-6 sm:px-6 sm:py-8 2xl:max-w-[110rem]">
        {showWelcomeBanner && (
          <section className="mb-6 flex flex-wrap items-center justify-between gap-4 rounded-2xl border border-sky-400/20 bg-sky-400/[0.06] p-5 sm:p-6">
            <h1 className="text-base font-semibold text-zinc-100">
              Welcome to Relay — Add your media folders to start sharing
            </h1>
            <button type="button" onClick={() => openSettings('folders')} className="inline-flex items-center gap-2 rounded-full bg-white px-4 py-2 text-xs font-semibold text-zinc-950 hover:bg-zinc-200">
              <FolderPlus className="h-4 w-4" /> Add media folders
            </button>
          </section>
        )}
        {multiNode && activeTab !== 'drop' && (
          <nav aria-label="Filter by device" className="no-scrollbar mb-6 flex items-center gap-1.5 overflow-x-auto">
            <button type="button" aria-pressed={!deviceFilter} onClick={() => selectDevice('')} className={`shrink-0 rounded-full border px-3 py-1.5 text-xs font-medium ${!deviceFilter ? 'border-white/20 bg-white/[0.12] text-white' : 'border-white/[0.07] bg-white/[0.03] text-zinc-400 hover:text-white'}`}>
              All Devices
            </button>
            {nodes.map((node) => (
              <button key={node.id} type="button" aria-pressed={deviceFilter === node.id} aria-label={`${node.name}, ${node.online ? 'online' : 'offline'}`} onClick={() => selectDevice(node.id)} className={`flex shrink-0 items-center gap-2 rounded-full border px-3 py-1.5 text-xs font-medium ${deviceFilter === node.id ? 'border-white/20 bg-white/[0.12] text-white' : 'border-white/[0.07] bg-white/[0.03] text-zinc-400 hover:text-white'}`}>
                <span aria-hidden="true" className={`h-1.5 w-1.5 rounded-full ${node.online ? 'bg-emerald-400' : 'bg-zinc-600'}`} />
                {node.name}
                {!node.online && <span className="text-[10px] text-zinc-500">· offline</span>}
              </button>
            ))}
          </nav>
        )}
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
        ) : !filteredLibrary ? (
          <div role="status" aria-label="Loading library">
            <div aria-hidden="true" className="relay-shimmer mb-4 h-6 w-28 rounded-lg" />
            <div aria-hidden="true" className="relay-card-grid">
              {Array.from({ length: 8 }, (_, index) => (
                <div key={index} className="overflow-hidden rounded-2xl border border-white/[0.075] bg-[#111114]">
                  <div className="relay-shimmer aspect-video" />
                  <div className="space-y-2 p-2.5 sm:p-3.5">
                    <div className="relay-shimmer h-3.5 w-3/4 rounded" />
                    <div className="relay-shimmer h-3 w-1/2 rounded" />
                  </div>
                </div>
              ))}
            </div>
          </div>
        ) : (
          <div className="animate-fade-in">
            {activeTab === 'movies' && (
              <MoviesView
                movies={filteredLibrary.movies}
                rootName={rootName}
                other={filteredLibrary.other}
                shows={filteredLibrary.shows}
                showNodeName={showNodeName}
                onAddFolders={addFolders}
                firstRun={firstRun}
                progressMap={progressMap}
                onPlay={setPlayingItem}
                onClearProgress={handleClearProgress}
                allPlayableItems={allPlayableItems}
                onDownload={handleDownload}
              />
            )}

            {activeTab === 'shows' && (
              <ShowsView
                shows={filteredLibrary.shows}
                rootName={rootName}
                showNodeName={showNodeName}
                onAddFolders={addFolders}
                firstRun={firstRun}
                progressMap={progressMap}
                onPlay={setPlayingItem}
                selectedShowId={selectedShowId}
                onSelectShow={setSelectedShowId}
                onDownload={handleDownload}
              />
            )}

            {activeTab === 'photos' && (
              <PhotosView
                key={deviceFilter}
                photos={filteredLibrary.photos}
                rootName={rootName}
                albums={filteredLibrary.photoAlbums}
                showNodeName={showNodeName}
                onAddFolders={addFolders}
                firstRun={firstRun}
                initialPhotoId={pendingPhotoId}
                onClearInitialPhoto={() => setPendingPhotoId(null)}
                onDownload={handleDownload}
                onFileGone={handleFileGone}
              />
            )}

            {activeTab === 'drop' && !info.readOnly && info.uploadEnabled && (
              <DropView
                targetFolder={info.roots?.find((root) => root.id === info.uploadRootId)?.name}
              />
            )}
          </div>
        )}
      </main>

      {/* Subtle footer */}
      <footer className="border-t border-white/[0.05] py-4 text-center">
        <div className="mx-auto flex w-full max-w-7xl flex-wrap items-center justify-between gap-2 px-4 text-[11px] text-zinc-600 sm:px-6 2xl:max-w-[110rem]">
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
          showTitle={library?.shows.find((show) =>
            show.seasons.some((season) => season.episodes.some((ep) => ep.id === playingItem.id)),
          )?.title}
          onClose={() => setPlayingItem(null)}
          onProgressSaved={syncProgress}
          onDownload={handleDownload}
          onFileGone={handleFileGone}
          onUnreachable={loadLibraryData}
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
          onDownload={handleDownload}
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
