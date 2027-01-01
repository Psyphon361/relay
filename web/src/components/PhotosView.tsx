import { useEffect, useMemo, useState } from 'react';
import { createPortal } from 'react-dom';
import {
  ChevronLeft,
  ChevronRight,
  Download,
  FolderArchive,
  FolderPlus,
  Image as ImageIcon,
  X,
} from 'lucide-react';
import { checkMedia } from '../lib/api.ts';
import { allFolders, buildFolders, parentPath, type RootName } from '../lib/folders.ts';
import { formatBytes } from '../lib/utils.ts';
import type { MediaItem, PhotoAlbum } from '../types.ts';
import { FolderView } from './FolderView.tsx';
import { LayoutSwitch, useLayout } from './LayoutSwitch.tsx';
import { MediaList, useSorted, type ListRow } from './MediaList.tsx';
import { MediaThumb } from './MediaThumb.tsx';

const layouts = ['grid', 'list', 'folders'] as const;

interface PhotosViewProps {
  rootName: RootName;
  showNodeName: boolean;
  photos: MediaItem[];
  albums: PhotoAlbum[];
  initialPhotoId?: string | null;
  onClearInitialPhoto?: () => void;
  onDownload: (item: MediaItem) => void;
  onFileGone: () => void;
  /** Only provided on the host. */
  onAddFolders?: () => void;
  firstRun?: boolean;
}

export function PhotosView({
  rootName,
  showNodeName,
  photos,
  albums,
  initialPhotoId,
  onClearInitialPhoto,
  onDownload,
  onFileGone,
  onAddFolders,
  firstRun,
}: PhotosViewProps) {
  const [selectedAlbumKey, setSelectedAlbumKey] = useState<string>('__all__');
  // Tracked by id, so files removed from the list don't switch the open photo.
  // The index is where to land if the open photo itself is removed.
  const [lightbox, setLightbox] = useState<{ id: string; index: number; folder?: string } | null>(null);
  // Photo whose original the browser could not display, e.g. HEIC.
  const [failedPhotoId, setFailedPhotoId] = useState<string | null>(null);

  const [layout, setLayout] = useLayout('photos', layouts);

  const filteredPhotos = useMemo(() => {
    // Folders replace the albums, so an album chosen earlier must not hide any.
    if (selectedAlbumKey === '__all__' || layout === 'folders') return photos;
    return photos.filter(
      (p) => JSON.stringify([p.nodeId, p.rootId, p.album || '']) === selectedAlbumKey,
    );
  }, [photos, selectedAlbumKey, layout]);

  const folders = useMemo(() => buildFolders(photos, rootName, showNodeName), [photos, rootName, showNodeName]);
  const rows = useMemo(() => filteredPhotos.map((photo): ListRow => ({
    id: photo.id, title: photo.name, fullName: photo.name,
    place: [showNodeName && photo.nodeName, rootName(photo), ...parentPath(photo.relPath)].filter(Boolean).join('/'),
    size: photo.size, time: Date.parse(photo.modTime), episodes: 0, thumbUrl: photo.thumbUrl || photo.streamUrl, kind: 'photo', file: photo,
  })), [filteredPhotos, rootName, showNodeName]);
  const { sorted, order, setOrder } = useSorted(rows);

  // Next and previous follow what is on screen: the folder, or the sorted list.
  const lightboxFolder = lightbox?.folder;
  const sequence = useMemo(() => {
    if (lightboxFolder !== undefined) return allFolders(folders).find((folder) => folder.key === lightboxFolder)?.items ?? [];
    return layout === 'list' ? sorted.map((row) => row.file!) : filteredPhotos;
  }, [lightboxFolder, folders, layout, sorted, filteredPhotos]);
  const openPhoto = (photo: MediaItem, folder?: string) => setLightbox({ id: photo.id, index: 0, folder });

  let lightboxIndex: number | null = null;
  if (lightbox && sequence.length > 0) {
    const found = sequence.findIndex((p) => p.id === lightbox.id);
    lightboxIndex = found >= 0 ? found : Math.min(lightbox.index, sequence.length - 1);
  }
  const showPhoto = (index: number) => setLightbox({ id: sequence[index].id, index, folder: lightboxFolder });
  const closeLightbox = () => setLightbox(null);

  useEffect(() => {
    if (!lightbox) return;
    if (lightboxIndex === null) {
      closeLightbox();
    } else if (lightboxIndex !== lightbox.index || sequence[lightboxIndex].id !== lightbox.id) {
      showPhoto(lightboxIndex);
    }
  }, [lightbox, lightboxIndex, sequence]);

  const activeAlbum = useMemo(() => {
    if (selectedAlbumKey === '__all__') return null;
    return (
      albums.find((a) => JSON.stringify([a.nodeId, a.rootId, a.relPath]) === selectedAlbumKey) ?? null
    );
  }, [albums, selectedAlbumKey]);

  useEffect(() => {
    if (selectedAlbumKey !== '__all__' && !activeAlbum) {
      setSelectedAlbumKey('__all__');
      closeLightbox();
    }
  }, [selectedAlbumKey, activeAlbum]);

  // Open lightbox directly when jumping from global search
  useEffect(() => {
    if (!initialPhotoId) return;
    setSelectedAlbumKey('__all__');
    const idx = photos.findIndex((p) => p.id === initialPhotoId);
    if (idx >= 0) {
      setLightbox({ id: initialPhotoId, index: idx });
    }
    onClearInitialPhoto?.();
  }, [initialPhotoId, photos, onClearInitialPhoto]);

  // Lightbox keyboard navigation
  useEffect(() => {
    if (lightboxIndex === null) return;
    const prevOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';

    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        closeLightbox();
      } else if (e.key === 'ArrowRight') {
        showPhoto((lightboxIndex + 1) % sequence.length);
      } else if (e.key === 'ArrowLeft') {
        showPhoto((lightboxIndex - 1 + sequence.length) % sequence.length);
      }
    };

    window.addEventListener('keydown', onKey);
    return () => {
      document.body.style.overflow = prevOverflow;
      window.removeEventListener('keydown', onKey);
    };
  }, [lightboxIndex, sequence]);

  const activePhoto =
    lightboxIndex !== null ? sequence[lightboxIndex] ?? null : null;
  const previewOnly = activePhoto !== null && activePhoto.id === failedPhotoId;

  const handleImageError = (photo: MediaItem) => {
    setFailedPhotoId(photo.id);
    void checkMedia(photo.streamUrl).then((state) => {
      if (state === 'gone') onFileGone();
    });
  };

  return (
    <div className="space-y-8">
      {/* Album Filter Strip */}
      {albums.length > 0 && layout !== 'folders' && (
        <section>
          <div className="mb-3 flex items-baseline justify-between">
            <h2 className="text-lg font-semibold tracking-tight text-zinc-100">
              Albums
            </h2>
            <span className="font-mono text-xs text-zinc-500">
              {albums.length} {albums.length === 1 ? 'album' : 'albums'}
            </span>
          </div>

          <div className="no-scrollbar -mx-4 flex gap-3 overflow-x-auto px-4 pb-2 sm:mx-0 sm:px-0">
            {/* All Photos pill card */}
            <button
              type="button"
              onClick={() => setSelectedAlbumKey('__all__')}
              className={`flex w-32 shrink-0 sm:w-44 flex-col justify-between rounded-2xl border p-3.5 text-left transition-all ${
                selectedAlbumKey === '__all__'
                  ? 'border-white/25 bg-white/[0.1] text-white shadow-[0_8px_24px_-12px_rgba(0,0,0,0.8)]'
                  : 'border-white/[0.07] bg-[#111114] text-zinc-300 hover:border-white/[0.15] hover:bg-[#16161b]'
              }`}
            >
              <div className="flex h-9 w-9 items-center justify-center rounded-xl border border-white/10 bg-white/[0.05]">
                <ImageIcon className="h-4 w-4" strokeWidth={1.7} />
              </div>
              <div className="mt-4">
                <p className="truncate text-[13px] font-medium">All Photos</p>
                <p className="mt-0.5 font-mono text-[11px] text-zinc-500">
                  {photos.length} items
                </p>
              </div>
            </button>

            {albums.map((album) => {
              const key = JSON.stringify([album.nodeId, album.rootId, album.relPath]);
              const active = selectedAlbumKey === key;
              return (
                <div
                  key={key}
                  className={`group relative flex w-44 shrink-0 sm:w-56 flex-col overflow-hidden rounded-2xl border transition-all ${
                    active
                      ? 'border-sky-400/50 bg-[#15181f] shadow-[0_8px_28px_-12px_rgba(56,189,248,0.28)]'
                      : 'border-white/[0.07] bg-[#111114] hover:border-white/[0.16] hover:bg-[#15151a]'
                  }`}
                >
                  <button
                    type="button"
                    onClick={() => setSelectedAlbumKey(key)}
                    className="block w-full text-left focus:outline-none"
                  >
                    <div className="relative h-24 w-full overflow-hidden">
                      <MediaThumb
                        src={album.coverThumbUrl}
                        alt={album.title}
                        kind="photo"
                        aspectClass="h-full w-full"
                        compact
                        imgClassName="group-hover:scale-[1.04]"
                      />
                      <div className="absolute inset-0 bg-gradient-to-t from-black/80 via-black/15 to-transparent" />
                      <div className="absolute right-2.5 bottom-2 rounded-full border border-white/15 bg-black/55 px-2 py-0.5 font-mono text-[10px] text-zinc-200 backdrop-blur-md">
                        {album.count}
                      </div>
                    </div>

                    <div className="px-3.5 pt-2.5 pb-1.5">
                      <p title={album.title} className="truncate text-[13px] font-medium text-zinc-100">
                        {album.title}
                      </p>
                      {showNodeName && album.nodeName && (
                        <span className="mt-1.5 inline-block max-w-full truncate rounded-full border border-white/[0.08] bg-white/[0.04] px-2 py-0.5 text-[10px] text-zinc-400">{album.nodeName}</span>
                      )}
                    </div>
                  </button>

                  <div className="px-3.5 pb-3">
                    <a
                      href={album.zipUrl}
                      download
                      className="inline-flex items-center gap-1.5 rounded-full border border-white/[0.08] bg-white/[0.04] px-2.5 py-1 text-[11px] font-medium text-zinc-300 transition-colors hover:border-white/[0.18] hover:bg-white/[0.1] hover:text-white"
                    >
                      <FolderArchive className="h-3 w-3" />
                      <span className="sm:hidden">Download .zip</span>
                      <span className="hidden sm:inline">Download Album (.zip)</span>
                    </a>
                  </div>
                </div>
              );
            })}
          </div>
        </section>
      )}

      {/* Photo Grid */}
      <section>
        <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
          <div className="flex min-w-0 items-baseline gap-2.5">
            <h2 className="truncate text-lg font-semibold tracking-tight text-zinc-100">
              {activeAlbum && layout !== 'folders' ? activeAlbum.title : 'Photos'}
            </h2>
            <span className="font-mono text-xs text-zinc-500">
              {filteredPhotos.length}
            </span>
          </div>

          <div className="flex flex-wrap items-center gap-2">
          {activeAlbum && layout !== 'folders' && (
            <a
              href={activeAlbum.zipUrl}
              download
              className="flex items-center gap-1.5 rounded-full border border-white/[0.12] bg-white/[0.06] px-3.5 py-1.5 text-xs font-medium text-zinc-100 transition-colors hover:border-white/[0.22] hover:bg-white/[0.12]"
            >
              <FolderArchive className="h-3.5 w-3.5" />
              <span>Download Album (.zip)</span>
            </a>
          )}
          {photos.length > 0 && <LayoutSwitch available={layouts} layout={layout} onChange={setLayout} />}
          </div>
        </div>

        {filteredPhotos.length === 0 ? (
          <div className="flex flex-col items-center justify-center rounded-3xl border border-dashed border-white/[0.09] bg-[#111114]/50 px-6 py-20 text-center">
            <div className="mb-3 flex h-12 w-12 items-center justify-center rounded-2xl border border-white/[0.08] bg-white/[0.03] text-zinc-500">
              <ImageIcon className="h-5 w-5" strokeWidth={1.6} />
            </div>
            <p className="text-sm font-medium text-zinc-300">{firstRun ? 'Welcome to Relay' : 'No photos found'}</p>
            <p className="mt-1 text-xs text-zinc-500">
              {firstRun
                ? 'Add your media folders to start sharing.'
                : onAddFolders
                ? 'Add a folder with images to your library, or hit Refresh.'
                : 'Images shared by the host will show up here.'}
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
              const photo = photos.find((p) => p.id === id);
              if (photo) openPhoto(photo);
            }}
            onDownload={onDownload}
          />
        ) : layout === 'folders' ? (
          <FolderView page="photos" folders={folders} columns={[3, 4, 6]} noun={['photo', 'photos']} renderItem={(photo, folder) => <PhotoTile key={photo.id} photo={photo} onOpen={() => openPhoto(photo, folder.key)} />} />
        ) : (
          <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-3 sm:gap-3 md:grid-cols-4 lg:grid-cols-5">
            {filteredPhotos.map((photo) => <PhotoTile key={photo.id} photo={photo} onOpen={() => openPhoto(photo)} />)}
          </div>
        )}
      </section>

      {/* Fullscreen Lightbox */}
      {activePhoto &&
        lightboxIndex !== null &&
        createPortal(
          <div
            className="fixed inset-0 z-50 flex flex-col bg-black/95 backdrop-blur-2xl animate-fade-in"
            role="dialog"
            aria-modal="true"
            aria-label={activePhoto.name}
          >
            {/* Top bar */}
            <div className="flex items-center justify-between gap-4 border-b border-white/[0.08] px-4 py-3 sm:px-6">
              <div className="min-w-0">
                <p title={activePhoto.name} className="truncate text-sm font-medium text-zinc-100">
                  {activePhoto.name}
                </p>
                <p className="truncate font-mono text-[11px] text-zinc-500">
                  {lightboxIndex + 1} / {sequence.length} ·{' '}
                  {formatBytes(activePhoto.size)}
                  {activePhoto.album ? ` · ${activePhoto.album}` : ''}
                </p>
              </div>

              <div className="flex shrink-0 items-center gap-2">
                <a
                  href={activePhoto.downloadUrl}
                  download={activePhoto.name}
                  onClick={(e) => {
                    e.preventDefault();
                    onDownload(activePhoto);
                  }}
                  aria-label="Download"
                  className="flex h-9 items-center gap-1.5 rounded-full border border-white/[0.12] bg-white/[0.08] px-3 sm:px-3.5 text-xs font-medium text-white transition-colors hover:bg-white/[0.16]"
                >
                  <Download className="h-3.5 w-3.5" />
                  <span className="hidden sm:inline">Download</span>
                </a>
                <button
                  type="button"
                  onClick={closeLightbox}
                  aria-label="Close lightbox"
                  className="flex h-9 w-9 items-center justify-center rounded-full border border-white/[0.1] bg-white/[0.06] text-zinc-200 transition-colors hover:bg-white/[0.15] hover:text-white"
                >
                  <X className="h-4 w-4" />
                </button>
              </div>
            </div>

            {/* Image area */}
            <div className="relative flex min-h-0 flex-1 items-center justify-center overflow-hidden p-2 sm:p-8">
              <img
                key={`${activePhoto.id}:${previewOnly}`}
                src={previewOnly ? activePhoto.thumbUrl : activePhoto.streamUrl}
                alt={activePhoto.name}
                onError={previewOnly ? undefined : () => handleImageError(activePhoto)}
                className="max-h-full max-w-full rounded-lg object-contain shadow-2xl select-none"
              />
              {previewOnly && (
                <p className="pointer-events-none absolute bottom-3 left-1/2 w-max max-w-[90%] -translate-x-1/2 rounded-full border border-white/15 bg-black/70 px-3 py-1 text-center text-[11px] text-zinc-300 backdrop-blur-md">
                  Preview only, download for the original
                </p>
              )}

              {sequence.length > 1 && (
                <>
                  <button
                    type="button"
                    onClick={() =>
                      showPhoto(
                        (lightboxIndex - 1 + sequence.length) %
                          sequence.length,
                      )
                    }
                    aria-label="Previous photo"
                    className="absolute top-1/2 left-2 flex h-9 w-9 sm:h-11 sm:w-11 -translate-y-1/2 items-center justify-center rounded-full border border-white/15 bg-black/55 text-white backdrop-blur-md transition-colors hover:bg-black/80 sm:left-6"
                  >
                    <ChevronLeft className="h-5 w-5" />
                  </button>
                  <button
                    type="button"
                    onClick={() =>
                      showPhoto((lightboxIndex + 1) % sequence.length)
                    }
                    aria-label="Next photo"
                    className="absolute top-1/2 right-2 flex h-9 w-9 sm:h-11 sm:w-11 -translate-y-1/2 items-center justify-center rounded-full border border-white/15 bg-black/55 text-white backdrop-blur-md transition-colors hover:bg-black/80 sm:right-6"
                  >
                    <ChevronRight className="h-5 w-5" />
                  </button>
                </>
              )}
            </div>
          </div>,
          document.body,
        )}
    </div>
  );
}

function PhotoTile({ photo, onOpen }: { photo: MediaItem; onOpen: () => void }) {
  return (
    <button
      type="button"
      onClick={onOpen}
      className="group relative overflow-hidden rounded-xl border border-white/[0.07] bg-[#111114] focus:ring-2 focus:ring-sky-400/50 focus:outline-none"
    >
      <MediaThumb
        src={photo.thumbUrl || photo.streamUrl}
        alt={photo.name}
        ext={photo.ext}
        size={photo.size}
        kind="photo"
        aspectClass="aspect-square"
        compact
        imgClassName="group-hover:scale-[1.04]"
      />
      <div className="pointer-events-none absolute inset-x-0 bottom-0 bg-gradient-to-t from-black/80 via-black/30 to-transparent p-2.5 opacity-0 transition-opacity duration-150 group-hover:opacity-100">
        <p className="truncate text-left text-[11px] font-medium text-zinc-100">
          {photo.name}
        </p>
      </div>
    </button>
  );
}
