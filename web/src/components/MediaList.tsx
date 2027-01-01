import { useMemo, useState } from 'react';
import { ArrowDown, ArrowUp, Download } from 'lucide-react';
import { sortRows, type SortOrder } from '../lib/folders.ts';
import { formatBytes } from '../lib/utils.ts';
import type { MediaItem } from '../types.ts';
import { MediaThumb } from './MediaThumb.tsx';

export type SortKey = 'title' | 'place' | 'size' | 'time' | 'episodes';

export interface ListRow {
  id: string;
  title: string;
  /** Shown when hovering over the title. */
  fullName: string;
  /** The folder it is stored in. */
  place: string;
  size: number;
  /** Date in milliseconds. */
  time: number;
  episodes: number;
  thumbUrl?: string;
  kind: 'video' | 'photo' | 'show';
  /** Watched so far, in percent. */
  progress?: number;
  /** Missing for shows, which are downloaded by episode. */
  file?: MediaItem;
}

const labels: Record<SortKey, string> = { title: 'Name', place: 'Folder', size: 'Size', time: 'Date', episodes: 'Episodes' };
const dateFormat = new Intl.DateTimeFormat(undefined, { day: 'numeric', month: 'short', year: 'numeric' });

export const byName: SortOrder<SortKey> = { by: 'title', descending: false };

function show(row: ListRow, key: SortKey): string {
  switch (key) {
    case 'title': return row.title;
    case 'place': return row.place;
    case 'size': return formatBytes(row.size);
    case 'time': return Number.isNaN(row.time) ? '' : dateFormat.format(row.time);
    case 'episodes': return `${row.episodes} ${row.episodes === 1 ? 'episode' : 'episodes'}`;
  }
}

/** Sorted rows, for callers that also need the order. */
export function useSorted(rows: ListRow[]) {
  const [order, setOrder] = useState(byName);
  const sorted = useMemo(() => sortRows(rows, order), [rows, order]);
  return { sorted, order, setOrder };
}

interface MediaListProps {
  rows: ListRow[];
  /** Columns after the name and folder. */
  columns: SortKey[];
  order: SortOrder<SortKey>;
  onOrder: (order: SortOrder<SortKey>) => void;
  onOpen: (id: string) => void;
  onDownload?: (item: MediaItem) => void;
}

export function MediaList({ rows, columns, order, onOrder, onOpen, onDownload }: MediaListProps) {
  // Newest and largest are what people look for first.
  const sortBy = (by: SortKey) => onOrder(by === order.by ? { by, descending: !order.descending } : { by, descending: by !== 'title' && by !== 'place' });
  const Arrow = order.descending ? ArrowDown : ArrowUp;
  const template = { gridTemplateColumns: `minmax(0, 2.2fr) minmax(0, 1.5fr) ${columns.map(() => '6.5rem').join(' ')} 2rem` };
  const keys: SortKey[] = ['title', 'place', ...columns];

  return (
    <div>
      {/* Phones have no room for columns. */}
      <div className="mb-3 flex items-center gap-2 sm:hidden">
        <label className="flex items-center gap-2 text-xs text-zinc-500">
          Sort by
          <select value={order.by} onChange={(event) => sortBy(event.target.value as SortKey)} className="rounded-full border border-white/[0.1] bg-[#111114] px-3 py-2 text-xs text-zinc-200 focus:border-sky-400/50 focus:outline-none">
            {keys.map((key) => <option key={key} value={key}>{labels[key]}</option>)}
          </select>
        </label>
        <button type="button" onClick={() => sortBy(order.by)} aria-label={order.descending ? 'Descending. Change to ascending' : 'Ascending. Change to descending'} className="flex h-9 w-9 items-center justify-center rounded-full border border-white/[0.1] bg-[#111114] text-zinc-300">
          <Arrow className="h-3.5 w-3.5" />
        </button>
      </div>

      <div className="overflow-hidden rounded-2xl border border-white/[0.07] bg-[#111114]/70">
        <div style={template} className="hidden items-center gap-4 border-b border-white/[0.07] px-4 sm:grid">
          {keys.map((key) => (
            <button
              key={key}
              type="button"
              onClick={() => sortBy(key)}
              aria-label={`Sort by ${labels[key].toLowerCase()}${key === order.by ? (order.descending ? ', now descending' : ', now ascending') : ''}`}
              className={`flex items-center gap-1 py-2.5 text-xs font-medium transition-colors focus-visible:outline-2 focus-visible:outline-sky-400 ${columns.includes(key) ? 'justify-end' : ''} ${key === order.by ? 'text-zinc-100' : 'text-zinc-500 hover:text-zinc-200'}`}
            >
              {labels[key]}
              {key === order.by && <Arrow className="h-3 w-3" />}
            </button>
          ))}
        </div>
        <ul className="divide-y divide-white/[0.05]">
          {rows.map((row) => (
            // Rows off screen are skipped when drawing, which matters with thousands.
            <li key={row.id} className="relative transition-colors [contain-intrinsic-size:auto_4rem] [content-visibility:auto] hover:bg-white/[0.03]">
              <button type="button" onClick={() => onOpen(row.id)} title={row.fullName} className="block w-full py-2.5 pr-14 pl-3 text-left focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-sky-400 sm:px-4">
                <span style={template} className="flex items-center gap-x-3 sm:grid sm:gap-4">
                  <span className="flex min-w-0 flex-1 items-center gap-3">
                    <span className={`relative block shrink-0 overflow-hidden rounded-lg ${row.kind === 'photo' ? 'h-11 w-11' : 'h-11 w-[4.9rem]'}`}>
                      <MediaThumb src={row.thumbUrl} alt={row.title} kind={row.kind} aspectClass="h-full w-full" compact />
                      {!!row.progress && <span className="absolute inset-x-0 bottom-0 h-0.5 bg-white/20"><span className="block h-full bg-sky-400" style={{ width: `${row.progress}%` }} /></span>}
                    </span>
                    <span className="min-w-0 flex-1">
                      <span className="block truncate text-[13px] leading-normal font-medium text-zinc-100">{row.title}</span>
                      <span className="mt-1 block truncate text-[11px] leading-normal text-zinc-500 sm:hidden">{row.place}</span>
                      <span className="mt-0.5 block truncate text-[11px] leading-normal text-zinc-500 sm:hidden">{columns.map((key) => show(row, key)).filter(Boolean).join(' · ')}</span>
                    </span>
                  </span>
                  <span className="hidden truncate text-xs text-zinc-500 sm:block">{row.place}</span>
                  {columns.map((key) => <span key={key} className="hidden text-right text-xs text-zinc-400 tabular-nums sm:block">{key === 'episodes' ? row.episodes : show(row, key)}</span>)}
                </span>
              </button>
              {row.file && onDownload && (
                <a
                  href={row.file.downloadUrl}
                  download={row.file.name}
                  onClick={(event) => {
                    event.preventDefault();
                    onDownload(row.file!);
                  }}
                  aria-label={`Download ${row.file.name}`}
                  title={`Download ${row.file.name}`}
                  className="absolute top-1/2 right-2.5 flex h-9 w-9 -translate-y-1/2 items-center justify-center rounded-full text-zinc-500 transition-colors hover:bg-white/[0.08] hover:text-zinc-100 focus-visible:outline-2 focus-visible:outline-sky-400"
                >
                  <Download className="h-4 w-4" strokeWidth={1.7} />
                </a>
              )}
            </li>
          ))}
        </ul>
      </div>
    </div>
  );
}
