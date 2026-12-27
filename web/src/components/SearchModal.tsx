import { useEffect, useMemo, useRef, useState } from 'react';
import {
  File as FileIcon,
  Film,
  Image as ImageIcon,
  Search,
  Tv,
  X,
} from 'lucide-react';
import { formatBytes, formatEpisodeCode, matchesQuery, normalizeExt } from '../lib/utils.ts';
import type { LibraryResponse, MediaItem, Show } from '../types.ts';

interface SearchResult {
  id: string;
  type: 'movie' | 'show' | 'episode' | 'photo' | 'other';
  title: string;
  subtitle: string;
  badge: string;
  item?: MediaItem;
  show?: Show;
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

    return all.slice(0, 40);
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
        e.preventDefault();
        activateResult(results[activeIndex]);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [results, activeIndex, onClose]);

  const getIcon = (type: SearchResult['type']) => {
    if (type === 'show') return Tv;
    if (type === 'photo') return ImageIcon;
    if (type === 'other') return FileIcon;
    return Film;
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-start justify-center px-4 pt-[12vh]"
      role="dialog"
      aria-modal="true"
      aria-label="Global search"
    >
      <div
        onClick={onClose}
        className="animate-fade-in absolute inset-0 bg-black/75 backdrop-blur-md"
      />

      <div className="animate-scale-in relative flex max-h-[70vh] w-full max-w-xl flex-col overflow-hidden rounded-3xl border border-white/[0.11] bg-[#111114]/95 shadow-[0_36px_100px_-20px_rgba(0,0,0,0.95)] backdrop-blur-2xl">
        {/* Input */}
        <div className="flex items-center gap-3 border-b border-white/[0.08] px-4 py-3.5">
          <Search className="h-4 w-4 shrink-0 text-zinc-400" strokeWidth={1.9} />
          <input
            ref={inputRef}
            type="text"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Search movies, shows, episodes, photos, files…"
            className="w-full bg-transparent text-[14px] text-zinc-100 placeholder:text-zinc-500 focus:outline-none"
          />
          {query && (
            <button
              type="button"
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
        </div>

        {/* Results */}
        <div ref={listRef} className="flex-1 overflow-y-auto p-2">
          {results.length === 0 ? (
            <div className="py-12 text-center text-xs text-zinc-500">
              No matches for “{query}”
            </div>
          ) : (
            results.map((result, idx) => {
              const Icon = getIcon(result.type);
              const active = idx === activeIndex;
              return (
                <button
                  key={result.id}
                  data-idx={idx}
                  type="button"
                  onMouseEnter={() => setActiveIndex(idx)}
                  onClick={() => activateResult(result)}
                  className={`flex w-full items-center gap-3 rounded-2xl px-3 py-2.5 text-left transition-colors ${
                    active ? 'bg-white/[0.09]' : 'hover:bg-white/[0.05]'
                  }`}
                >
                  <div
                    className={`flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border ${
                      active
                        ? 'border-sky-400/30 bg-sky-400/10 text-sky-300'
                        : 'border-white/[0.07] bg-white/[0.03] text-zinc-400'
                    }`}
                  >
                    <Icon className="h-4 w-4" strokeWidth={1.7} />
                  </div>

                  <div className="min-w-0 flex-1">
                    <p className="truncate text-[13px] font-medium text-zinc-100">
                      {result.title}
                    </p>
                    <p className="truncate text-[11px] text-zinc-500">
                      {result.subtitle}
                    </p>
                  </div>

                  <span className="shrink-0 rounded-full border border-white/[0.08] bg-white/[0.04] px-2 py-0.5 text-[10px] font-medium text-zinc-400">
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
