import {
  Film,
  Image as ImageIcon,
  Lock,
  RefreshCw,
  Search,
  Settings,
  Share2,
  Tv,
  Upload,
} from 'lucide-react';
import { searchShortcut } from '../lib/utils.ts';
import type { InfoResponse, TabId } from '../types.ts';

interface TopNavProps {
  info: InfoResponse;
  activeTab: TabId;
  onTabChange: (tab: TabId) => void;
  onOpenSearch: () => void;
  onRefresh: () => void;
  isRefreshing: boolean;
  onOpenShare: () => void;
  onOpenSettings: () => void;
  onLogout?: () => void;
  counts: {
    movies: number;
    shows: number;
    photos: number;
  };
}

export function TopNav({
  info,
  activeTab,
  onTabChange,
  onOpenSearch,
  onRefresh,
  isRefreshing,
  onOpenShare,
  onOpenSettings,
  onLogout,
  counts,
}: TopNavProps) {
  const canUpload = !info.readOnly && info.uploadEnabled;

  const tabs: Array<{ id: TabId; label: string; icon: typeof Film; count?: number }> = [
    { id: 'movies', label: 'Movies', icon: Film, count: counts.movies },
    { id: 'shows', label: 'Shows', icon: Tv, count: counts.shows },
    { id: 'photos', label: 'Photos', icon: ImageIcon, count: counts.photos },
  ];

  if (canUpload) {
    tabs.push({ id: 'drop', label: 'Drop', icon: Upload });
  }

  return (
    <header className="sticky top-0 z-40 border-b border-white/[0.07] bg-[#09090b]/75 backdrop-blur-xl">
      {/* Two rows (brand and actions, then tabs) until there is room to centre the tabs between them */}
      <div className="mx-auto grid w-full max-w-7xl grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 px-4 pt-3 sm:px-6 xl:grid-cols-[minmax(0,1fr)_auto_minmax(max-content,1fr)] xl:py-3 2xl:max-w-[110rem]">
        {/* Brand + nodeName pill */}
        <div className="col-start-1 row-start-1 flex min-w-0 items-center gap-2.5">
          <button
            type="button"
            onClick={() => onTabChange('movies')}
            className="group flex shrink-0 items-center gap-2.5 focus:outline-none"
          >
            <span className="relative flex h-8 w-8 shrink-0 items-center justify-center rounded-xl border border-white/12 bg-gradient-to-b from-white/[0.12] to-white/[0.03] shadow-[inset_0_1px_0_rgba(255,255,255,0.18)]">
              <span className="h-2.5 w-2.5 rounded-full bg-sky-400 shadow-[0_0_12px_rgba(56,189,248,0.85)] transition-transform duration-200 group-hover:scale-110" />
            </span>
            <span className="text-[15px] font-semibold tracking-tight text-zinc-100 max-[359px]:sr-only">
              Relay
            </span>
          </button>

          {/* title on a wrapper keeps the truncated name readable */}
          <span title={`${info.nodeName} · ${info.hostname}`} className="hidden min-w-0 sm:flex">
            <span className="max-w-[160px] truncate rounded-full border border-white/[0.08] bg-white/[0.04] px-2.5 py-0.5 text-[11px] font-medium text-zinc-400">
              {info.nodeName}
            </span>
          </span>

          {info.readOnly && (
            <span className="hidden shrink-0 rounded-full border border-amber-400/20 bg-amber-400/10 px-2 py-0.5 text-[10px] font-medium tracking-wide whitespace-nowrap text-amber-300 uppercase md:inline-flex">
              Read-only
            </span>
          )}
        </div>

        {/* Segmented Tabs */}
        <div className="col-span-2 row-start-2 -mx-4 mt-3 border-t border-white/[0.05] px-4 py-2 sm:-mx-6 sm:px-6 xl:col-span-1 xl:col-start-2 xl:row-start-1 xl:m-0 xl:border-0 xl:p-0">
          <nav
            aria-label="Primary"
            className="flex w-full items-center gap-0.5 rounded-full border border-white/[0.08] bg-[#111114]/90 p-1 shadow-[inset_0_1px_0_rgba(255,255,255,0.04)] md:mx-auto md:w-max"
          >
            {tabs.map((tab) => {
              const Icon = tab.icon;
              const active = activeTab === tab.id;
              return (
                <button
                  key={tab.id}
                  type="button"
                  onClick={() => onTabChange(tab.id)}
                  aria-current={active ? 'page' : undefined}
                  className={`relative flex flex-auto items-center justify-center gap-1.5 rounded-full px-1.5 py-1.5 text-[12px] font-medium whitespace-nowrap transition-all duration-150 min-[400px]:px-3 md:flex-none md:px-3.5 md:text-[13px] ${
                    active
                      ? 'bg-white/[0.12] text-white shadow-[0_1px_2px_rgba(0,0,0,0.4),inset_0_1px_0_rgba(255,255,255,0.12)]'
                      : 'text-zinc-400 hover:text-zinc-100'
                  }`}
                >
                  <Icon className="h-3.5 w-3.5 shrink-0 max-[399px]:hidden" strokeWidth={1.8} />
                  <span>{tab.label}</span>
                  {tab.count != null && tab.count > 0 && (
                    <span
                      className={`hidden font-mono text-[10px] min-[480px]:inline ${
                        active ? 'text-zinc-300' : 'text-zinc-500'
                      }`}
                    >
                      {tab.count}
                    </span>
                  )}
                </button>
              );
            })}
          </nav>
        </div>

        {/* Actions */}
        <div className="col-start-2 row-start-1 flex shrink-0 items-center gap-1 justify-self-end sm:gap-2 xl:col-start-3">
          <button
            type="button"
            onClick={onOpenSearch}
            title={`Search (${searchShortcut})`}
            aria-label="Search"
            className="flex h-9 items-center gap-2 rounded-full border border-white/[0.08] bg-white/[0.04] px-3 text-[13px] text-zinc-400 transition-colors hover:border-white/[0.16] hover:bg-white/[0.08] hover:text-zinc-100"
          >
            <Search className="h-3.5 w-3.5" strokeWidth={1.9} />
            <span className="hidden lg:inline">Search</span>
            <kbd className="hidden rounded border border-white/10 bg-black/40 px-1.5 py-0.5 font-mono text-[10px] whitespace-nowrap text-zinc-500 lg:inline">
              {searchShortcut}
            </kbd>
          </button>

          <button
            type="button"
            onClick={onRefresh}
            disabled={isRefreshing}
            title="Refresh library"
            aria-label="Refresh library"
            className="flex h-9 w-9 items-center justify-center rounded-full border border-white/[0.08] bg-white/[0.04] text-zinc-400 transition-colors hover:border-white/[0.16] hover:bg-white/[0.08] hover:text-zinc-100 disabled:opacity-50"
          >
            <RefreshCw
              className={`h-3.5 w-3.5 ${isRefreshing ? 'animate-spin text-sky-400' : ''}`}
              strokeWidth={1.9}
            />
          </button>

          <button
            type="button"
            onClick={onOpenShare}
            className="flex h-9 items-center gap-1.5 rounded-full border border-white/[0.14] bg-white/[0.09] px-3.5 text-[13px] font-medium text-zinc-100 shadow-[inset_0_1px_0_rgba(255,255,255,0.12)] transition-all hover:border-white/[0.24] hover:bg-white/[0.14]"
          >
            <Share2 className="h-3.5 w-3.5" strokeWidth={1.9} />
            <span className="hidden sm:inline">Share</span>
          </button>

          {info.isLocalHost === true && (
            <button
              type="button"
              onClick={onOpenSettings}
              title="Settings"
              aria-label="Settings"
              className="flex h-9 w-9 items-center justify-center rounded-full border border-white/[0.08] bg-white/[0.04] text-zinc-400 transition-colors hover:border-white/[0.16] hover:bg-white/[0.08] hover:text-zinc-100"
            >
              <Settings className="h-4 w-4" strokeWidth={1.8} />
            </button>
          )}

          {info.authRequired && onLogout && (
            <button
              type="button"
              onClick={onLogout}
              title="Lock session"
              aria-label="Lock session"
              className="flex h-9 w-9 items-center justify-center rounded-full border border-white/[0.08] bg-white/[0.04] text-zinc-400 transition-colors hover:border-white/[0.16] hover:bg-white/[0.08] hover:text-zinc-100"
            >
              <Lock className="h-3.5 w-3.5" strokeWidth={1.9} />
            </button>
          )}
        </div>
      </div>
    </header>
  );
}
