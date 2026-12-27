import { useState } from 'react';
import { File, Film, Image as ImageIcon, Tv } from 'lucide-react';
import { formatBytes, normalizeExt } from '../lib/utils.ts';

interface MediaThumbProps {
  src?: string;
  alt: string;
  ext?: string;
  size?: number;
  kind?: 'video' | 'show' | 'photo' | 'other' | string;
  className?: string;
  imgClassName?: string;
  aspectClass?: string;
  compact?: boolean;
}

export function MediaThumb({
  src,
  alt,
  ext,
  size,
  kind = 'video',
  className = '',
  imgClassName = '',
  aspectClass = 'aspect-video',
  compact = false,
}: MediaThumbProps) {
  const [failed, setFailed] = useState(false);
  const [loaded, setLoaded] = useState(false);

  const showFallback = !src || failed;
  const extLabel = ext ? normalizeExt(ext) : '';

  const Icon =
    kind === 'photo'
      ? ImageIcon
      : kind === 'show'
        ? Tv
        : kind === 'video'
          ? Film
          : File;

  return (
    <div
      className={`relative overflow-hidden bg-gradient-to-br from-[#16161b] via-[#101014] to-[#0b0b0e] ${aspectClass} ${className}`}
    >
      {!showFallback && (
        <img
          src={src}
          alt={alt}
          loading="lazy"
          decoding="async"
          onLoad={() => setLoaded(true)}
          onError={() => setFailed(true)}
          className={`h-full w-full object-cover transition-all duration-300 ${
            loaded ? 'opacity-100' : 'opacity-0'
          } ${imgClassName}`}
        />
      )}

      {showFallback && (
        <div className="absolute inset-0 flex flex-col items-center justify-center p-3 text-center select-none">
          {/* Subtle grid hairline texture */}
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-0 opacity-[0.06]"
            style={{
              backgroundImage:
                'linear-gradient(to right, rgba(255,255,255,0.6) 1px, transparent 1px), linear-gradient(to bottom, rgba(255,255,255,0.6) 1px, transparent 1px)',
              backgroundSize: '20px 20px',
            }}
          />
          <div className="pointer-events-none absolute inset-0 bg-[radial-gradient(circle_at_50%_35%,rgba(56,189,248,0.09),transparent_62%)]" />

          <div
            className={`relative flex items-center justify-center rounded-xl border border-white/10 bg-white/[0.03] text-zinc-400 shadow-inner ${
              compact ? 'h-8 w-8' : 'mb-2.5 h-11 w-11'
            }`}
          >
            <Icon className={compact ? 'h-4 w-4' : 'h-5 w-5'} strokeWidth={1.6} />
          </div>

          {!compact && (extLabel || size != null) && (
            <div className="relative flex flex-wrap items-center justify-center gap-1.5">
              {extLabel && (
                <span className="rounded-md border border-white/10 bg-white/[0.05] px-1.5 py-0.5 font-mono text-[10px] font-medium tracking-wider text-zinc-300">
                  {extLabel}
                </span>
              )}
              {size != null && size > 0 && (
                <span className="font-mono text-[10px] text-zinc-500">
                  {formatBytes(size)}
                </span>
              )}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
