import { useEffect, useRef, useState, useSyncExternalStore, type ReactNode } from 'react';
import { ChevronDown } from 'lucide-react';
import { allFolders, coverOf, type Folder } from '../lib/folders.ts';
import type { MediaItem } from '../types.ts';
import { MediaThumb } from './MediaThumb.tsx';

const ROWS = 2;
const MAX_SUBFOLDERS = 6;

// Kept while the page is loaded, so that visiting another view changes nothing.
const opened = { movies: new Set<string>(), photos: new Set<string>() };
/** Folders showing all their files, or, with a trailing "/", all their subfolders. */
const expanded = { movies: new Set<string>(), photos: new Set<string>() };

const wide = window.matchMedia('(min-width: 64rem)');
const medium = window.matchMedia('(min-width: 40rem)');
const onResize = (listener: () => void) => {
  for (const query of [wide, medium]) query.addEventListener('change', listener);
  return () => { for (const query of [wide, medium]) query.removeEventListener('change', listener); };
};

/** Height of the page header, below which a folder's heading stays in view. */
function useHeaderHeight() {
  const [height, setHeight] = useState(0);
  useEffect(() => {
    const header = document.querySelector('header');
    if (!header) return;
    const observer = new ResizeObserver(() => setHeight(header.offsetHeight));
    observer.observe(header);
    return () => observer.disconnect();
  }, []);
  return height;
}

interface FolderViewProps {
  page: 'movies' | 'photos';
  folders: Folder[];
  /** Columns on a phone, a tablet and a computer. */
  columns: [number, number, number];
  noun: [string, string];
  renderItem: (item: MediaItem, folder: Folder) => ReactNode;
}

export function FolderView({ page, folders, columns, noun, renderItem }: FolderViewProps) {
  const [, redraw] = useState(0);
  const header = useHeaderHeight();
  const size = useSyncExternalStore(onResize, () => (wide.matches ? 2 : medium.matches ? 1 : 0));
  const everything = allFolders(folders);
  const count = folders.filter((folder) => !folder.loose).length;

  const change = (update: () => void) => {
    update();
    redraw((n) => n + 1);
  };
  const close = (folder: Folder) => {
    for (const { key } of allFolders([folder])) {
      opened[page].delete(key);
      expanded[page].delete(key);
      expanded[page].delete(`${key}/`);
    }
  };
  const link = 'rounded-md px-1 py-1.5 text-zinc-400 transition-colors hover:text-zinc-100 focus-visible:outline-2 focus-visible:outline-sky-400';

  return (
    <div>
      <div className="mb-2 flex items-center justify-between gap-3 text-xs text-zinc-500">
        <span>{count} {count === 1 ? 'folder' : 'folders'}</span>
        <span className="flex items-center gap-2">
          <button type="button" className={link} onClick={() => change(() => everything.forEach(({ key }) => opened[page].add(key)))}>Expand all</button>
          <span aria-hidden="true" className="h-3 w-px bg-white/15" />
          <button type="button" className={link} onClick={() => change(() => folders.forEach(close))}>Collapse all</button>
        </span>
      </div>
      <div className="space-y-1">
        {folders.map((folder) => (
          <FolderSection
            key={folder.key}
            folder={folder}
            header={header}
            columns={columns[size]}
            noun={noun}
            renderItem={renderItem}
            isOpen={(key) => opened[page].has(key)}
            isExpanded={(key) => expanded[page].has(key)}
            onToggle={(target) => change(() => (opened[page].has(target.key) ? close(target) : opened[page].add(target.key)))}
            onExpand={(key) => change(() => { if (!expanded[page].delete(key)) expanded[page].add(key); })}
          />
        ))}
      </div>
    </div>
  );
}

interface FolderSectionProps {
  folder: Folder;
  header: number;
  columns: number;
  noun: [string, string];
  renderItem: (item: MediaItem, folder: Folder) => ReactNode;
  isOpen: (key: string) => boolean;
  isExpanded: (key: string) => boolean;
  onToggle: (folder: Folder) => void;
  onExpand: (key: string) => void;
}

function FolderSection(props: FolderSectionProps) {
  const { folder, header, columns, noun, renderItem, isOpen, isExpanded, onToggle, onExpand } = props;
  const section = useRef<HTMLDivElement>(null);
  const open = isOpen(folder.key);
  const { folders, items } = folder;
  const counted = (n: number) => `${n} ${n === 1 ? noun[0] : noun[1]}`;
  const summary = [counted(folder.total), folders.length > 0 && `${folders.length} ${folders.length === 1 ? 'subfolder' : 'subfolders'}`].filter(Boolean).join(' · ');
  const allSubfolders = isExpanded(`${folder.key}/`);
  // A folder that is open must not be hidden by the limit.
  const limited = folders.length > MAX_SUBFOLDERS && !folders.slice(MAX_SUBFOLDERS).some((f) => isOpen(f.key));
  const all = isExpanded(folder.key);
  const visible = columns * ROWS;

  // What is above shrinks away, so bring the folder back into view.
  const shrink = (action: () => void) => {
    action();
    requestAnimationFrame(() => {
      if (section.current && section.current.getBoundingClientRect().top < header) section.current.scrollIntoView();
    });
  };

  return (
    <div ref={section} style={{ scrollMarginTop: header }} className={`min-w-0 ${open ? 'col-span-full pb-5' : ''}`}>
      <div style={open ? { top: header } : undefined} className={open ? 'sticky z-10 -mx-2 bg-[#09090b]/95 px-2 backdrop-blur-md' : ''}>
        <button
          type="button"
          aria-expanded={open}
          onClick={() => (open ? shrink(() => onToggle(folder)) : onToggle(folder))}
          className={`group flex w-full items-center gap-3.5 rounded-xl text-left focus-visible:outline-2 focus-visible:outline-sky-400 ${open ? 'py-3' : 'py-2'}`}
        >
          {!open && (
            <span className="block h-12 w-12 shrink-0 overflow-hidden rounded-xl">
              <FolderCover folder={folder} />
            </span>
          )}
          <span className={`flex min-w-0 flex-1 ${open ? 'flex-wrap items-baseline gap-x-2.5' : 'flex-col'}`}>
            <span className={`min-w-0 font-semibold break-words text-zinc-50 ${open ? 'text-base' : 'text-sm'}`}>
              {folder.parents.length > 0 && <span className="font-normal text-zinc-500">{folder.parents.join(' / ')} / </span>}
              {folder.name}
            </span>
            <span className={`text-xs text-zinc-500 ${open ? '' : 'mt-0.5'}`}>{summary}</span>
          </span>
          <ChevronDown className={`h-4 w-4 shrink-0 text-zinc-500 transition-transform group-hover:text-zinc-200 ${open ? '' : '-rotate-90'}`} />
        </button>
      </div>

      {open && folders.length > 0 && (
        <>
          <div className="grid grid-cols-1 gap-x-7 gap-y-1 sm:grid-cols-2 lg:grid-cols-3">
            {(limited && !allSubfolders ? folders.slice(0, MAX_SUBFOLDERS) : folders).map((child) => <FolderSection key={child.key} {...props} folder={child} />)}
          </div>
          {limited && <MoreButton less={allSubfolders} label={`Show all ${folders.length} subfolders`} onClick={() => (allSubfolders ? shrink(() => onExpand(`${folder.key}/`)) : onExpand(`${folder.key}/`))} />}
        </>
      )}

      {open && items.length > 0 && (
        <>
          {folders.length > 0 && (
            <p className="mt-4 mb-2.5 text-[13px] font-semibold text-zinc-300">
              {noun[1][0].toUpperCase() + noun[1].slice(1)} in {folder.name} <span className="ml-1 font-normal text-zinc-500">{items.length}</span>
            </p>
          )}
          <div style={{ gridTemplateColumns: `repeat(${columns}, minmax(0, 1fr))` }} className="grid gap-1.5 sm:gap-2">
            {(all ? items : items.slice(0, visible)).map((item) => renderItem(item, folder))}
          </div>
          {items.length > visible && <MoreButton less={all} label={`Show all ${counted(items.length)}`} onClick={() => (all ? shrink(() => onExpand(folder.key)) : onExpand(folder.key))} />}
        </>
      )}
    </div>
  );
}

function FolderCover({ folder }: { folder: Folder }) {
  const cover = coverOf(folder);
  const photo = cover.kind === 'photo';
  return <MediaThumb src={cover.thumbUrl || (photo ? cover.streamUrl : undefined)} alt={folder.name} kind={photo ? 'photo' : 'video'} aspectClass="h-full w-full" compact />;
}

function MoreButton({ less, label, onClick }: { less: boolean; label: string; onClick: () => void }) {
  return (
    <button type="button" onClick={onClick} className="mt-2.5 flex w-full items-center justify-center gap-2 rounded-full bg-white/[0.06] px-4 py-2.5 text-xs font-medium text-zinc-300 transition-colors hover:bg-white/[0.1] hover:text-white focus-visible:outline-2 focus-visible:outline-sky-400">
      {less ? 'Show less' : label}
      <ChevronDown className={`h-3.5 w-3.5 text-zinc-500 ${less ? 'rotate-180' : ''}`} />
    </button>
  );
}
