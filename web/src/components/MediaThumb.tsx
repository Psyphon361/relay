import { useState } from 'react';
import { File, Film, Image as ImageIcon, Tv } from 'lucide-react';
import { parseReleaseName } from '../lib/titles.ts';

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

function titleInitials(name: string): string {
  return parseReleaseName(name)
    .title.split(/[\s._-]+/)
    .map((word) => word.replace(/[^\p{L}\p{N}]/gu, ''))
    .filter(Boolean)
    // Numbers stay whole so "Episode 1" and "Episode 12" differ.
    .map((word) => (/^\d+$/.test(word) ? word : Array.from(word)[0]))
    .slice(0, 2)
    .join('')
    .toUpperCase();
}

function titleHue(name: string): number {
  let hash = 0;
  for (let i = 0; i < name.length; i++) hash = (hash * 31 + name.charCodeAt(i)) >>> 0;
  return hash % 360;
}

export function MediaThumb({
  src,
  alt,
  kind = 'video',
  className = '',
  imgClassName = '',
  aspectClass = 'aspect-video',
  compact = false,
}: MediaThumbProps) {
  // Tracked per source, so a new src starts loading afresh.
  const [failedSrc, setFailedSrc] = useState<string | null>(null);
  const [loadedPicture, setLoadedPicture] = useState<string | null>(null);

  // Signed links are renewed now and then; the path alone says which picture it
  // is, so a renewal keeps the image on screen.
  const picture = src?.split('?')[0];
  const showFallback = !src || failedSrc === src;
  const loaded = loadedPicture === picture;

  const Icon =
    kind === 'photo'
      ? ImageIcon
      : kind === 'show'
        ? Tv
        : kind === 'video'
          ? Film
          : File;

  // Camera-style photo and file names make meaningless initials.
  const initials = kind === 'video' || kind === 'show' ? titleInitials(alt) : '';
  const hue = titleHue(alt);

  return (
    <div
      className={`relative overflow-hidden bg-gradient-to-br from-[#16161b] via-[#101014] to-[#0b0b0e] ${aspectClass} ${className}`}
    >
      {!showFallback && !loaded && (
        <div aria-hidden="true" className="relay-shimmer absolute inset-0" />
      )}

      {!showFallback && (
        <img
          key={picture}
          src={src}
          alt={alt}
          loading="lazy"
          decoding="async"
          onLoad={() => setLoadedPicture(picture ?? null)}
          onError={() => setFailedSrc(src)}
          className={`relative h-full w-full object-cover transition-all duration-300 ${
            loaded ? 'opacity-100' : 'opacity-0'
          } ${imgClassName}`}
        />
      )}

      {showFallback && (
        <div
          aria-hidden="true"
          className="absolute inset-0 flex flex-col items-center justify-center gap-1.5 select-none"
          style={{
            backgroundImage: `radial-gradient(120% 90% at 20% 0%, hsl(${hue} 55% 42% / 0.38), transparent 70%), radial-gradient(100% 80% at 90% 100%, hsl(${(hue + 50) % 360} 50% 36% / 0.24), transparent 70%)`,
          }}
        >
          {initials ? (
            <>
              <span
                className={`font-semibold tracking-tight text-white/75 ${compact ? 'text-base' : 'text-3xl sm:text-4xl'}`}
              >
                {initials}
              </span>
              {!compact && <Icon className="h-3.5 w-3.5 text-white/30" strokeWidth={1.6} />}
            </>
          ) : (
            <Icon
              className={`text-white/45 ${compact ? 'h-4 w-4' : 'h-6 w-6'}`}
              strokeWidth={1.6}
            />
          )}
        </div>
      )}
    </div>
  );
}
