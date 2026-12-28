import { useEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import {
  AlertTriangle,
  Check,
  Copy,
  Download,
  ExternalLink,
  Info,
  X,
} from 'lucide-react';
import { checkMedia } from '../lib/api.ts';
import { getProgress, saveProgress } from '../lib/progress.ts';
import { useScrollLock } from '../lib/scrollLock.ts';
import { episodeTitle, parseReleaseName } from '../lib/titles.ts';
import {
  buildIinaUrl,
  buildVlcUrl,
  copyText,
  downloadPlaylist,
  externalPlayers,
  formatBytes,
  formatDuration,
  formatEpisodeCode,
  getAbsoluteUrl,
  getCodecWarning,
  isAndroid,
  isIOS,
  isMacOS,
  normalizeExt,
} from '../lib/utils.ts';
import type { MediaItem } from '../types.ts';

interface VideoPlayerModalProps {
  item: MediaItem;
  showTitle?: string;
  onClose: () => void;
  onProgressSaved: () => void;
  onDownload: (item: MediaItem) => void;
  onFileGone: () => void;
  onUnreachable: () => void;
}

const vlcButtonClass =
  'flex items-center justify-center gap-1.5 rounded-full border border-white/[0.1] bg-white/[0.05] px-3 py-1.5 text-xs font-medium whitespace-nowrap text-zinc-100 transition-colors hover:border-orange-400/40 hover:bg-orange-500/15 hover:text-orange-100';

// Once dismissed, the codec notice stays hidden until the page is reloaded.
let codecNoticeDismissed = false;

export function VideoPlayerModal({
  item,
  showTitle,
  onClose,
  onProgressSaved,
  onDownload,
  onFileGone,
  onUnreachable,
}: VideoPlayerModalProps) {
  // Null once closed, so a late file check reports nothing.
  const activeIdRef = useRef<string | null>(item.id);
  const videoRef = useRef<HTMLVideoElement>(null);
  const dialogRef = useRef<HTMLDivElement>(null);
  const lastSavedRef = useRef<number>(0);
  const hasResumedRef = useRef<boolean>(false);

  const [copied, setCopied] = useState(false);
  const [mediaError, setMediaError] = useState<string | null>(null);
  const [resumedAt, setResumedAt] = useState<number | null>(null);
  const [selectedSubtitleId, setSelectedSubtitleId] = useState('');
  const [codecDismissed, setCodecDismissed] = useState(codecNoticeDismissed);

  const subtitles = item.subtitles ?? [];
  const crossOrigin = useMemo(() => {
    if (item.subtitles?.length) return 'anonymous';
    try {
      return new URL(item.streamUrl, window.location.href).origin !== window.location.origin
        ? 'anonymous'
        : undefined;
    } catch {
      return undefined;
    }
  }, [item.streamUrl, item.subtitles]);

  const externalAbsUrl = useMemo(
    () => getAbsoluteUrl(item.externalStreamUrl || item.streamUrl),
    [item.externalStreamUrl, item.streamUrl],
  );
  const vlcUrl = useMemo(() => buildVlcUrl(externalAbsUrl), [externalAbsUrl]);
  const iinaUrl = useMemo(() => buildIinaUrl(externalAbsUrl), [externalAbsUrl]);
  const codecWarning = useMemo(
    () => getCodecWarning(item.ext, item.mime, item.name),
    [item.ext, item.mime, item.name],
  );

  const persistCurrent = (force = false) => {
    const video = videoRef.current;
    if (!video || !Number.isFinite(video.duration) || video.duration <= 0) return;
    const now = Date.now();
    if (!force && now - lastSavedRef.current < 3000) return;
    lastSavedRef.current = now;
    saveProgress(item.id, video.currentTime, video.duration);
    onProgressSaved();
  };

  useEffect(() => {
    hasResumedRef.current = false;
    setMediaError(null);
    setResumedAt(null);
    setSelectedSubtitleId('');
  }, [item.id]);

  useEffect(() => {
    const video = videoRef.current;
    if (!video) return;
    const syncSubtitleSelection = () => {
      const showingTrack = Array.from(video.querySelectorAll('track')).find(
        (element) => element.track.mode === 'showing',
      );
      setSelectedSubtitleId(showingTrack?.dataset.subtitleId ?? '');
    };
    const tracks = video.textTracks;
    tracks.addEventListener('change', syncSubtitleSelection);
    tracks.addEventListener('addtrack', syncSubtitleSelection);
    tracks.addEventListener('removetrack', syncSubtitleSelection);
    syncSubtitleSelection();
    return () => {
      tracks.removeEventListener('change', syncSubtitleSelection);
      tracks.removeEventListener('addtrack', syncSubtitleSelection);
      tracks.removeEventListener('removetrack', syncSubtitleSelection);
    };
  }, [item.id]);

  const selectSubtitle = (id: string) => {
    const video = videoRef.current;
    if (!video) return;
    const selectedTrack = Array.from(video.querySelectorAll('track')).find(
      (element) => element.dataset.subtitleId === id,
    )?.track;
    for (const track of Array.from(video.textTracks)) {
      if (track.kind === 'subtitles' || track.kind === 'captions') {
        track.mode = track === selectedTrack ? 'showing' : 'disabled';
      }
    }
    setSelectedSubtitleId(id);
  };

  useScrollLock();

  // Take focus while open and hand it back afterwards. The wrapper is focused rather
  // than a button so that Space still toggles playback.
  useEffect(() => {
    const previousFocus = document.activeElement;
    dialogRef.current?.focus();
    return () => {
      if (previousFocus instanceof HTMLElement) previousFocus.focus();
    };
  }, []);

  // Escape is handled in the capture phase so overlays underneath never see it.
  useEffect(() => {
    const onEscape = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      e.preventDefault();
      e.stopImmediatePropagation();
      persistCurrent(true);
      onClose();
    };
    window.addEventListener('keydown', onEscape, true);
    return () => window.removeEventListener('keydown', onEscape, true);
  }, [onClose, item.id]);

  // Keyboard shortcuts
  useEffect(() => {
    const handleKey = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null;
      if (target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.tagName === 'SELECT')) {
        return;
      }
      const video = videoRef.current;

      if (!video) return;

      if (e.key === ' ') {
        // Avoid double-toggle if focus is directly on a button or video control
        if (target?.tagName === 'BUTTON' || target?.tagName === 'A') return;
        e.preventDefault();
        if (video.paused) {
          void video.play();
        } else {
          video.pause();
        }
      } else if (e.key === 'ArrowLeft') {
        e.preventDefault();
        video.currentTime = Math.max(0, video.currentTime - 10);
      } else if (e.key === 'ArrowRight') {
        e.preventDefault();
        video.currentTime = Math.min(video.duration || Infinity, video.currentTime + 10);
      } else if (e.key === 'f' || e.key === 'F') {
        e.preventDefault();
        if (document.fullscreenElement) {
          void document.exitFullscreen();
        } else if (video.requestFullscreen) {
          void video.requestFullscreen();
        }
      }
    };

    window.addEventListener('keydown', handleKey);
    return () => window.removeEventListener('keydown', handleKey);
  }, [item.id]);

  const handleLoadedMetadata = () => {
    if (hasResumedRef.current) return;
    hasResumedRef.current = true;
    const video = videoRef.current;
    if (!video) return;
    const saved = getProgress(item.id);
    if (saved && saved.currentTime > 5 && saved.currentTime < (video.duration || Infinity) - 10) {
      video.currentTime = saved.currentTime;
      setResumedAt(saved.currentTime);
    }
  };

  useEffect(() => {
    activeIdRef.current = item.id;
    return () => {
      activeIdRef.current = null;
    };
  }, [item.id]);

  // A missing file raises the same media error as an unsupported codec.
  const handleMediaError = async () => {
    const state = await checkMedia(item.streamUrl);
    if (activeIdRef.current !== item.id) return;
    if (state === 'gone') {
      setMediaError('This file is no longer available.');
      onFileGone();
    } else if (state === 'unreachable') {
      setMediaError('Could not reach this file. Check the device sharing it, then reopen it.');
      onUnreachable();
    } else {
      setMediaError(
        `This browser could not play the video. Open it in ${externalPlayers}, or download it.`,
      );
    }
  };

  const handleCopyUrl = async () => {
    const ok = await copyText(externalAbsUrl);
    if (ok) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 2000);
    }
  };

  const handleClose = () => {
    persistCurrent(true);
    onClose();
  };

  const epCode = formatEpisodeCode(item.season, item.episode);
  const release = parseReleaseName(item.title);
  const title = epCode ? episodeTitle(item.title, item.season, item.episode) : release.title;
  const context = epCode
    ? showTitle && parseReleaseName(showTitle).title
    : release.year;
  const notice = mediaError ?? (codecDismissed ? null : codecWarning?.message);
  const warn = codecWarning?.severity === 'warn';

  // Portalled above other overlays (z-50) and below the toast (z-60).
  return createPortal(
    <div
      ref={dialogRef}
      tabIndex={-1}
      className="fixed inset-0 z-[55] flex items-center justify-center p-2 outline-none sm:p-6"
      role="dialog"
      aria-modal="true"
      aria-label={title}
    >
      <div
        onClick={handleClose}
        className="animate-fade-in absolute inset-0 bg-black/85 backdrop-blur-xl"
      />

      <div className="animate-scale-in relative flex max-h-[95dvh] w-full max-w-5xl flex-col overflow-hidden rounded-3xl border border-white/[0.1] bg-[#0c0c0f] shadow-[0_40px_100px_-20px_rgba(0,0,0,0.95)]">
        {/* Top bar */}
        <div className="flex items-center justify-between gap-4 border-b border-white/[0.07] px-4 py-3 sm:px-5">
          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-2">
              {epCode && (
                <span className="shrink-0 rounded-md border border-sky-400/25 bg-sky-400/10 px-1.5 py-0.5 font-mono text-[10px] font-medium text-sky-300">
                  {epCode}
                </span>
              )}
              <h2 title={item.name} className="truncate text-sm font-semibold text-zinc-100 sm:text-[15px]">
                {title}
              </h2>
            </div>
            <div className="mt-0.5 flex flex-wrap items-center gap-2 text-[11px] text-zinc-500">
              {context && (
                <>
                  <span className="max-w-full truncate">{context}</span>
                  <span>·</span>
                </>
              )}
              <span className="font-mono">{normalizeExt(item.ext)}</span>
              <span>·</span>
              <span className="font-mono">{formatBytes(item.size)}</span>
              {resumedAt != null && (
                <>
                  <span>·</span>
                  <span className="text-sky-400">Resumed at {formatDuration(resumedAt)}</span>
                </>
              )}
            </div>
          </div>

          <button
            type="button"
            onClick={handleClose}
            aria-label="Close player"
            className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full border border-white/[0.09] bg-white/[0.04] text-zinc-300 transition-colors hover:bg-white/[0.12] hover:text-white"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        {/* Codec / Error Banner */}
        {notice && (
          <div
            role={mediaError ? 'alert' : undefined}
            className={`flex items-center gap-2 border-b px-4 text-xs sm:px-5 ${
              mediaError
                ? 'border-rose-500/30 bg-rose-500/15 py-2.5 font-medium text-rose-100'
                : warn
                  ? 'border-amber-400/15 bg-amber-400/[0.06] py-1.5 text-amber-200'
                  : 'border-sky-400/15 bg-sky-400/[0.05] py-1.5 text-sky-200'
            }`}
          >
            {mediaError || warn ? (
              <AlertTriangle className={`h-3.5 w-3.5 shrink-0 ${mediaError ? 'text-rose-400' : 'text-amber-400'}`} />
            ) : (
              <Info className="h-3.5 w-3.5 shrink-0 text-sky-400" />
            )}
            <span title={notice} className={`min-w-0 flex-1 ${mediaError ? '' : 'line-clamp-2 sm:line-clamp-1'}`}>
              {notice}
            </span>
            {!mediaError && (
              <button
                type="button"
                onClick={() => {
                  codecNoticeDismissed = true;
                  setCodecDismissed(true);
                }}
                aria-label="Dismiss notice"
                className="flex h-6 w-6 shrink-0 items-center justify-center rounded-full opacity-70 hover:bg-white/10 hover:opacity-100"
              >
                <X className="h-3.5 w-3.5" />
              </button>
            )}
          </div>
        )}

        {/* Video stage */}
        <div className="relative flex aspect-video min-h-0 w-full items-center justify-center bg-black">
          <video
            key={item.id}
            ref={videoRef}
            crossOrigin={crossOrigin}
            src={item.streamUrl}
            controls
            playsInline
            autoPlay
            preload="metadata"
            onLoadedMetadata={handleLoadedMetadata}
            onTimeUpdate={() => persistCurrent(false)}
            onPause={() => persistCurrent(true)}
            onEnded={() => persistCurrent(true)}
            onError={() => void handleMediaError()}
            className="absolute inset-0 h-full w-full bg-black outline-none"
          >
            {subtitles.map((subtitle) => (
              <track
                key={subtitle.id}
                data-subtitle-id={subtitle.id}
                kind="subtitles"
                label={subtitle.label}
                srcLang={subtitle.lang || 'en'}
                src={subtitle.url}
              />
            ))}
          </video>
        </div>

        {/* Action bar */}
        <div className="flex flex-wrap items-center justify-between gap-2.5 border-t border-white/[0.07] bg-[#0e0e12] px-4 py-3 sm:px-5">
          <div className="grid w-full grid-cols-2 gap-2 sm:flex sm:w-auto sm:flex-wrap sm:items-center">
            {subtitles.length > 0 && (
              <label className="col-span-2 flex items-center gap-1.5 text-xs font-medium text-zinc-300">
                <span>CC</span>
                <select
                  aria-label="Subtitles (CC)"
                  value={selectedSubtitleId}
                  onChange={(event) => selectSubtitle(event.currentTarget.value)}
                  className="min-w-0 flex-1 rounded-full sm:max-w-[12rem] border border-white/[0.1] bg-[#18181c] px-2.5 py-1.5 text-xs text-zinc-100 focus-visible:outline-2 focus-visible:outline-sky-400"
                >
                  <option value="">Off</option>
                  {subtitles.map((subtitle) => (
                    <option key={subtitle.id} value={subtitle.id}>{subtitle.label}</option>
                  ))}
                </select>
              </label>
            )}
            {isIOS || isAndroid ? (
              <a href={vlcUrl} className={vlcButtonClass}>
                <ExternalLink className="h-3.5 w-3.5" />
                <span>Open in VLC</span>
              </a>
            ) : (
              <button
                type="button"
                onClick={() => downloadPlaylist(epCode ? `${epCode} ${title}` : title, externalAbsUrl)}
                title="Downloads a small playlist file. Open it with VLC."
                className={vlcButtonClass}
              >
                <ExternalLink className="h-3.5 w-3.5" />
                <span>VLC playlist (.m3u)</span>
              </button>
            )}

            {isMacOS && (
              <a
                href={iinaUrl}
                className="flex items-center justify-center gap-1.5 rounded-full border border-white/[0.1] bg-white/[0.05] px-3 py-1.5 text-xs font-medium whitespace-nowrap text-zinc-100 transition-colors hover:border-sky-400/40 hover:bg-sky-500/15 hover:text-sky-100"
              >
                <ExternalLink className="h-3.5 w-3.5" />
                <span>Open in IINA</span>
              </a>
            )}

            <button
              type="button"
              onClick={handleCopyUrl}
              className="flex items-center justify-center gap-1.5 rounded-full border border-white/[0.1] bg-white/[0.05] px-3 py-1.5 text-xs font-medium whitespace-nowrap text-zinc-100 transition-colors hover:border-white/[0.2] hover:bg-white/[0.1]"
            >
              {copied ? (
                <>
                  <Check className="h-3.5 w-3.5 text-emerald-400" />
                  <span className="text-emerald-300">Copied URL</span>
                </>
              ) : (
                <>
                  <Copy className="h-3.5 w-3.5" />
                  <span className="sm:hidden">Copy URL</span>
                  <span className="hidden sm:inline">Copy Stream URL</span>
                </>
              )}
            </button>
          </div>

          <div className="flex w-full items-center gap-3 sm:ml-auto sm:w-auto">
            <span className="hidden font-mono text-[10px] text-zinc-600 lg:inline">
              Space play · ←/→ ±10s · F full · Esc close
            </span>
            <a
              href={item.downloadUrl}
              download={item.name}
              onClick={(e) => {
                e.preventDefault();
                onDownload(item);
              }}
              className="flex flex-1 items-center justify-center gap-1.5 rounded-full bg-white px-3.5 py-1.5 text-xs font-semibold text-zinc-950 transition-colors hover:bg-zinc-200"
            >
              <Download className="h-3.5 w-3.5" />
              <span>Download</span>
            </a>
          </div>
        </div>
      </div>
    </div>,
    document.body,
  );
}
