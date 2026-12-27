import { useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertTriangle,
  Check,
  Copy,
  Download,
  ExternalLink,
  Info,
  Play,
  X,
} from 'lucide-react';
import { getProgress, saveProgress } from '../lib/progress.ts';
import {
  buildIinaUrl,
  buildVlcUrl,
  copyText,
  formatBytes,
  formatDuration,
  formatEpisodeCode,
  getAbsoluteUrl,
  getCodecWarning,
  normalizeExt,
} from '../lib/utils.ts';
import type { MediaItem } from '../types.ts';

interface VideoPlayerModalProps {
  item: MediaItem;
  onClose: () => void;
  onProgressSaved: () => void;
}

export function VideoPlayerModal({
  item,
  onClose,
  onProgressSaved,
}: VideoPlayerModalProps) {
  const videoRef = useRef<HTMLVideoElement>(null);
  const lastSavedRef = useRef<number>(0);
  const hasResumedRef = useRef<boolean>(false);

  const [copied, setCopied] = useState(false);
  const [mediaError, setMediaError] = useState<string | null>(null);
  const [resumedAt, setResumedAt] = useState<number | null>(null);
  const [selectedSubtitleId, setSelectedSubtitleId] = useState('');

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

  // Lock body scroll while player is open
  useEffect(() => {
    const prev = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    return () => {
      document.body.style.overflow = prev;
    };
  }, []);

  // Keyboard shortcuts
  useEffect(() => {
    const handleKey = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null;
      if (target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.tagName === 'SELECT')) {
        return;
      }
      const video = videoRef.current;

      if (e.key === 'Escape') {
        e.preventDefault();
        persistCurrent(true);
        onClose();
        return;
      }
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
  }, [onClose, item.id]);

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

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center p-2 sm:p-6"
      role="dialog"
      aria-modal="true"
      aria-label={item.title}
    >
      <div
        onClick={handleClose}
        className="animate-fade-in absolute inset-0 bg-black/85 backdrop-blur-xl"
      />

      <div className="animate-scale-in relative flex max-h-[95vh] w-full max-w-5xl flex-col overflow-hidden rounded-3xl border border-white/[0.1] bg-[#0c0c0f] shadow-[0_40px_100px_-20px_rgba(0,0,0,0.95)]">
        {/* Top bar */}
        <div className="flex items-center justify-between gap-4 border-b border-white/[0.07] px-4 py-3 sm:px-5">
          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-2">
              {epCode && (
                <span className="shrink-0 rounded-md border border-sky-400/25 bg-sky-400/10 px-1.5 py-0.5 font-mono text-[10px] font-medium text-sky-300">
                  {epCode}
                </span>
              )}
              <h2 className="truncate text-sm font-semibold text-zinc-100 sm:text-[15px]">
                {item.title}
              </h2>
            </div>
            <div className="mt-0.5 flex flex-wrap items-center gap-2 text-[11px] text-zinc-500">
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
        {(mediaError || codecWarning) && (
          <div
            className={`flex items-center justify-between gap-3 border-b px-4 py-2.5 text-xs sm:px-5 ${
              mediaError || codecWarning?.severity === 'warn'
                ? 'border-amber-400/20 bg-amber-400/[0.08] text-amber-200'
                : 'border-sky-400/20 bg-sky-400/[0.06] text-sky-200'
            }`}
          >
            <div className="flex items-start gap-2">
              {mediaError || codecWarning?.severity === 'warn' ? (
                <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-amber-400" />
              ) : (
                <Info className="mt-0.5 h-3.5 w-3.5 shrink-0 text-sky-400" />
              )}
              <span>{mediaError || codecWarning?.message}</span>
            </div>
            <a
              href={vlcUrl}
              className="hidden shrink-0 items-center gap-1 rounded-full border border-amber-400/30 bg-amber-400/15 px-2.5 py-1 text-[11px] font-medium text-amber-100 hover:bg-amber-400/25 sm:inline-flex"
            >
              <Play className="h-3 w-3" />
              <span>VLC</span>
            </a>
          </div>
        )}

        {/* Video stage */}
        <div className="relative flex aspect-video w-full items-center justify-center bg-black">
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
            onError={() =>
              setMediaError(
                'Browser could not decode this video stream. Use Open in VLC, Open in IINA, or Direct Download.',
              )
            }
            className="h-full w-full bg-black outline-none"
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
          <div className="flex flex-wrap items-center gap-2">
            {subtitles.length > 0 && (
              <label className="flex items-center gap-1.5 text-xs font-medium text-zinc-300">
                <span>CC</span>
                <select
                  aria-label="Subtitles (CC)"
                  value={selectedSubtitleId}
                  onChange={(event) => selectSubtitle(event.currentTarget.value)}
                  className="max-w-[12rem] rounded-full border border-white/[0.1] bg-[#18181c] px-2.5 py-1.5 text-xs text-zinc-100 focus-visible:outline-2 focus-visible:outline-sky-400"
                >
                  <option value="">Off</option>
                  {subtitles.map((subtitle) => (
                    <option key={subtitle.id} value={subtitle.id}>{subtitle.label}</option>
                  ))}
                </select>
              </label>
            )}
            <a
              href={vlcUrl}
              className="flex items-center gap-1.5 rounded-full border border-white/[0.1] bg-white/[0.05] px-3 py-1.5 text-xs font-medium text-zinc-100 transition-colors hover:border-orange-400/40 hover:bg-orange-500/15 hover:text-orange-100"
            >
              <ExternalLink className="h-3.5 w-3.5" />
              <span>Open in VLC</span>
            </a>

            <a
              href={iinaUrl}
              className="flex items-center gap-1.5 rounded-full border border-white/[0.1] bg-white/[0.05] px-3 py-1.5 text-xs font-medium text-zinc-100 transition-colors hover:border-sky-400/40 hover:bg-sky-500/15 hover:text-sky-100"
            >
              <ExternalLink className="h-3.5 w-3.5" />
              <span>Open in IINA</span>
            </a>

            <button
              type="button"
              onClick={handleCopyUrl}
              className="flex items-center gap-1.5 rounded-full border border-white/[0.1] bg-white/[0.05] px-3 py-1.5 text-xs font-medium text-zinc-100 transition-colors hover:border-white/[0.2] hover:bg-white/[0.1]"
            >
              {copied ? (
                <>
                  <Check className="h-3.5 w-3.5 text-emerald-400" />
                  <span className="text-emerald-300">Copied URL</span>
                </>
              ) : (
                <>
                  <Copy className="h-3.5 w-3.5" />
                  <span>Copy Stream URL</span>
                </>
              )}
            </button>
          </div>

          <div className="flex items-center gap-3">
            <span className="hidden font-mono text-[10px] text-zinc-600 lg:inline">
              Space play · ←/→ ±10s · F full · Esc close
            </span>
            <a
              href={item.downloadUrl}
              download={item.name}
              className="flex items-center gap-1.5 rounded-full bg-white px-3.5 py-1.5 text-xs font-semibold text-zinc-950 transition-colors hover:bg-zinc-200"
            >
              <Download className="h-3.5 w-3.5" />
              <span>Download</span>
            </a>
          </div>
        </div>
      </div>
    </div>
  );
}
