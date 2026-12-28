import { useEffect, useMemo, useRef, useState } from 'react';
import { Search, X } from 'lucide-react';
import { episodeTitle, parseReleaseName } from '../lib/titles.ts';
import { formatBytes, formatEpisodeCode, matchesQuery, normalizeExt } from '../lib/utils.ts';
import type { LibraryResponse, MediaItem, Show } from '../types.ts';
import { MediaThumb } from './MediaThumb.tsx';

interface SearchResult {
  id: string;
  type: 'movie' | 'show' | 'episode' | 'photo' | 'other';
  title: string;
  subtitle: string;
  badge: string;
  item?: MediaItem;
  show?: Show;
}

// Cleans up names for display only; runs after matching and slicing.
function toDisplay(result: SearchResult): SearchResult {
  const { type, item, show } = result;
  if (type === 'movie' && item) {
    const { title, year } = parseReleaseName(item.title);
    return { ...result, title, subtitle: [year, result.subtitle].filter(Boolean).join(' · ') };
  }
  if (type === 'show' && show) {
    return { ...result, title: parseReleaseName(show.title).title };
  }
  if (type === 'episode' && item && show) {
    const code = formatEpisodeCode(item.season, item.episode);
    const title = episodeTitle(item.title, item.season, item.episode);
    return {
      ...result,
      title: code ? `${code} · ${title}` : title,
      subtitle: `${parseReleaseName(show.title).title} · ${formatBytes(item.size)}`,
    };
  }
  return result;
}

function ResultThumb({ result }: { result: SearchResult }) {
  const { type, item, show } = result;
  const src =
    type === 'show'
      ? show?.thumbUrl
      : type === 'photo'
        ? item?.thumbUrl || item?.streamUrl
        : type === 'other'
          ? undefined
          : item?.thumbUrl;
  return (
    <div aria-hidden="true" className="h-10 w-16 shrink-0 overflow-hidden rounded-lg border border-white/[0.08] sm:h-12 sm:w-20">
      <MediaThumb
        src={src}
        alt={show?.title ?? item?.title ?? result.title}
        kind={type === 'show' || type === 'photo' || type === 'other' ? type : 'video'}
        aspectClass="h-full w-full"
        compact
      />
    </div>
  );
}

interface SearchModalProps {
  library: LibraryResponse;
  onClose: () => void;
  onPlayVideo: (item: MediaItem) => void;
  onOpenShow: (show: Show) => void;
  onOpenPhoto: (item: MediaItem) => void;
}

export function SearchModal({
  library,
  onClose,
  onPlayVideo,
  onOpenShow,
  onOpenPhoto,
}: SearchModalProps) {
  const [query, setQuery] = useState('');
  const [activeIndex, setActiveIndex] = useState(0);
  const [isPhone] = useState(() => window.matchMedia('(max-width: 639px)').matches);
  const inputRef = useRef<HTMLInputElement>(null);
  const listRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    inputRef.current?.focus();
    const prev = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    return () => {
      document.body.style.overflow = prev;
    };
  }, []);

  const results = useMemo<SearchResult[]>(() => {
    const all: SearchResult[] = [];

    for (const m of library.movies) {
      if (matchesQuery(query, m.title, m.name, m.relPath)) {
        all.push({
          id: `movie:${m.id}`,
          type: 'movie',
          title: m.title,
          subtitle: `${normalizeExt(m.ext)} · ${formatBytes(m.size)}`,
          badge: 'Movie',
          item: m,
        });
      }
    }

    for (const s of library.shows) {
      if (matchesQuery(query, s.title, s.relPath)) {
        all.push({
          id: `show:${s.id}`,
          type: 'show',
          title: s.title,
          subtitle: `${s.seasons.length} season${s.seasons.length === 1 ? '' : 's'} · ${s.episodeCount} ep${s.episodeCount === 1 ? '' : 's'}`,
          badge: 'Show',
          show: s,
        });
      }
      for (const season of s.seasons) {
        for (const ep of season.episodes) {
          const code = formatEpisodeCode(ep.season, ep.episode) || '';
          if (matchesQuery(query, s.title, ep.title, ep.name, code, ep.relPath)) {
            all.push({
              id: `ep:${ep.id}`,
              type: 'episode',
              title: code ? `${code} · ${ep.title}` : ep.title,
              subtitle: `${s.title} · ${formatBytes(ep.size)}`,
              badge: 'Episode',
              item: ep,
              show: s,
            });
          }
        }
      }
    }

    for (const p of library.photos) {
      if (matchesQuery(query, p.title, p.name, p.album, p.relPath)) {
        all.push({
          id: `photo:${p.id}`,
          type: 'photo',
          title: p.name,
          subtitle: `${p.album ? `${p.album} · ` : ''}${formatBytes(p.size)}`,
          badge: 'Photo',
          item: p,
        });
      }
    }

    for (const o of library.other) {
      if (matchesQuery(query, o.title, o.name, o.relPath)) {
        all.push({
          id: `other:${o.id}`,
          type: 'other',
          title: o.name,
          subtitle: `${normalizeExt(o.ext)} · ${formatBytes(o.size)}`,
          badge: 'File',
          item: o,
        });
      }
    }

    return all.slice(0, 40).map(toDisplay);
  }, [library, query]);

  useEffect(() => {
    setActiveIndex(0);
  }, [query]);

  // Keep active row scrolled into view
  useEffect(() => {
    const el = listRef.current?.querySelector(`[data-idx="${activeIndex}"]`);
    el?.scrollIntoView({ block: 'nearest' });
  }, [activeIndex]);

  const activateResult = (result: SearchResult | undefined) => {
    if (!result) return;
    onClose();
    if (result.type === 'show' && result.show) {
      onOpenShow(result.show);
    } else if ((result.type === 'movie' || result.type === 'episode') && result.item) {
      onPlayVideo(result.item);
    } else if (result.type === 'photo' && result.item) {
      onOpenPhoto(result.item);
    } else if (result.type === 'other' && result.item) {
      const a = document.createElement('a');
      a.href = result.item.downloadUrl;
      a.download = result.item.name;
      a.click();
    }
  };

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        onClose();
      } else if (e.key === 'ArrowDown') {
        e.preventDefault();
        setActiveIndex((prev) =>
          results.length === 0 ? 0 : (prev + 1) % results.length,
        );
      } else if (e.key === 'ArrowUp') {
        e.preventDefault();
        setActiveIndex((prev) =>
          results.length === 0 ? 0 : (prev - 1 + results.length) % results.length,
        );
      } else if (e.key === 'Enter') {
        // Let the clear and close buttons handle their own Enter.
        if ((e.target as HTMLElement | null)?.closest('[data-control]')) return;
        e.preventDefault();
        activateResult(results[activeIndex]);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [results, activeIndex, onClose]);

  return (
    <div
      className="fixed inset-0 z-50 flex items-start justify-center px-3 pt-3 sm:px-4 sm:pt-[12vh]"
      role="dialog"
      aria-modal="true"
      aria-label="Global search"
    >
      <div
        onClick={onClose}
        className="animate-fade-in absolute inset-0 bg-black/75 backdrop-blur-md"
      />

      <div className="animate-scale-in relative flex max-h-[calc(100dvh-1.5rem)] w-full max-w-2xl flex-col sm:max-h-[70vh] overflow-hidden rounded-3xl border border-white/[0.11] bg-[#111114]/95 shadow-[0_36px_100px_-20px_rgba(0,0,0,0.95)] backdrop-blur-2xl">
        {/* Input */}
        <div className="flex items-center gap-3 border-b border-white/[0.08] px-4 py-3.5">
          <Search className="h-4 w-4 shrink-0 text-zinc-400" strokeWidth={1.9} />
          <input
            ref={inputRef}
            type="text"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={isPhone ? 'Search library…' : 'Search movies, shows, episodes, photos, files…'}
            className="w-full min-w-0 bg-transparent text-base text-zinc-100 placeholder:text-zinc-500 focus:outline-none sm:text-[14px]"
          />
          {query && (
            <button
              type="button"
              data-control
              onClick={() => setQuery('')}
              aria-label="Clear search"
              className="flex h-6 w-6 shrink-0 items-center justify-center rounded-full bg-white/[0.06] text-zinc-400 hover:text-white"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          )}
          <kbd className="hidden rounded border border-white/10 bg-black/40 px-1.5 py-0.5 font-mono text-[10px] text-zinc-500 sm:inline">
            ESC
          </kbd>
          <button
            type="button"
            data-control
            onClick={onClose}
            className="shrink-0 text-[13px] font-medium text-sky-400 sm:hidden"
          >
            Close
          </button>
        </div>

        {/* Results */}
        <div ref={listRef} className="flex-1 overflow-y-auto p-2">
          {results.length === 0 ? (
            <div className="py-12 text-center text-xs text-zinc-500">
              No matches for “{query}”
            </div>
          ) : (
            results.map((result, idx) => {
              const active = idx === activeIndex;
              return (
                <button
                  key={result.id}
                  data-idx={idx}
                  type="button"
                  onMouseEnter={() => setActiveIndex(idx)}
                  onClick={() => activateResult(result)}
                  title={result.item?.name ?? result.show?.title}
                  className={`flex w-full items-center gap-3 rounded-2xl px-2 py-2 text-left transition-colors sm:px-3 ${
                    active ? 'bg-white/[0.09]' : 'hover:bg-white/[0.05]'
                  }`}
                >
                  <ResultThumb result={result} />

                  <div className="min-w-0 flex-1">
                    <p className="line-clamp-2 text-[13px] leading-snug font-medium break-words text-zinc-100">
                      {result.title}
                    </p>
                    <p className="mt-0.5 truncate text-[11px] text-zinc-500">
                      <span className="sm:hidden">{result.badge} · </span>
                      {result.subtitle}
                    </p>
                  </div>

                  <span className="hidden shrink-0 rounded-full border border-white/[0.08] bg-white/[0.04] px-2 py-0.5 text-[10px] font-medium text-zinc-400 sm:inline">
                    {result.badge}
                  </span>
                </button>
              );
            })
          )}
        </div>

        {/* Footer hints */}
        <div className="hidden items-center justify-between border-t border-white/[0.07] px-4 py-2 text-[10px] text-zinc-500 sm:flex">
          <span className="font-mono">↑↓ navigate · Enter open · Esc close</span>
          <span className="font-mono">{results.length} shown</span>
        </div>
      </div>
    </div>
  );
}
