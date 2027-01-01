import { useState } from 'react';
import { Folder, LayoutGrid, List } from 'lucide-react';

export type Layout = 'grid' | 'list' | 'folders';
type Page = 'movies' | 'shows' | 'photos';

const layouts = [
  { id: 'grid', label: 'Grid', icon: LayoutGrid },
  { id: 'list', label: 'List', icon: List },
  { id: 'folders', label: 'Folders', icon: Folder },
] as const;

/** The layout of one page, remembered on this device. */
export function useLayout(page: Page, available: readonly Layout[]): [Layout, (layout: Layout) => void] {
  const key = `relay:layout:${page}`;
  const [layout, setLayout] = useState<Layout>(() => {
    try {
      const saved = window.localStorage.getItem(key) as Layout | null;
      return saved && available.includes(saved) ? saved : 'grid';
    } catch {
      return 'grid';
    }
  });
  return [layout, (next) => {
    setLayout(next);
    try {
      window.localStorage.setItem(key, next);
    } catch {
      // Private windows may refuse. The choice then lasts until the page is left.
    }
  }];
}

export function LayoutSwitch({ available, layout, onChange }: { available: readonly Layout[]; layout: Layout; onChange: (layout: Layout) => void }) {
  return (
    <div role="group" aria-label="Layout" className="flex shrink-0 rounded-full bg-white/[0.06] p-[3px]">
      {layouts.filter(({ id }) => available.includes(id)).map(({ id, label, icon: Icon }) => (
        <button
          key={id}
          type="button"
          aria-pressed={id === layout}
          aria-label={label}
          title={label}
          onClick={() => onChange(id)}
          className={`flex items-center gap-1.5 rounded-full px-3 py-2 text-xs font-medium transition-colors focus-visible:outline-2 focus-visible:outline-sky-400 sm:py-1.5 ${id === layout ? 'bg-zinc-50 text-zinc-950' : 'text-zinc-400 hover:text-zinc-100'}`}
        >
          <Icon className="h-3.5 w-3.5" strokeWidth={1.8} />
          <span className="hidden sm:inline">{label}</span>
        </button>
      ))}
    </div>
  );
}
