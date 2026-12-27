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
      <div className="mx-auto flex max-w-7xl items-center justify-between gap-3 px-4 py-3 sm:px-6">
        {/* Brand + nodeName pill */}
        <div className="flex min-w-0 items-center gap-2.5">
          <button
            type="button"
            onClick={() => onTabChange('movies')}
            className="group flex items-center gap-2.5 focus:outline-none"
          >
            <span className="relative flex h-8 w-8 shrink-0 items-center justify-center rounded-xl border border-white/12 bg-gradient-to-b from-white/[0.12] to-white/[0.03] shadow-[inset_0_1px_0_rgba(255,255,255,0.18)]">
              <span className="h-2.5 w-2.5 rounded-full bg-sky-400 shadow-[0_0_12px_rgba(56,189,248,0.85)] transition-transform duration-200 group-hover:scale-110" />
            </span>
            <span className="text-[15px] font-semibold tracking-tight text-zinc-100 max-[359px]:sr-only">
              Relay
            </span>
          </button>

          <span
            title={info.hostname}
            className="hidden max-w-[160px] truncate rounded-full border border-white/[0.08] bg-white/[0.04] px-2.5 py-0.5 text-[11px] font-medium text-zinc-400 sm:inline-flex"
          >
            {info.nodeName}
          </span>

          {info.readOnly && (
            <span className="hidden rounded-full border border-amber-400/20 bg-amber-400/10 px-2 py-0.5 text-[10px] font-medium tracking-wide text-amber-300 uppercase md:inline-flex">
              Read-only
            </span>
          )}
        </div>

        {/* Desktop Segmented Tabs */}
        <nav
          aria-label="Primary"
          className="hidden items-center rounded-full border border-white/[0.08] bg-[#111114]/90 p-1 shadow-[inset_0_1px_0_rgba(255,255,255,0.04)] md:flex"
        >
          {tabs.map((tab) => {
            const Icon = tab.icon;
            const active = activeTab === tab.id;
            return (
              <button
                key={tab.id}
                type="button"
                onClick={() => onTabChange(tab.id)}
                className={`relative flex items-center gap-1.5 rounded-full px-3.5 py-1.5 text-[13px] font-medium transition-all duration-150 ${
                  active
                    ? 'bg-white/[0.12] text-white shadow-[0_1px_2px_rgba(0,0,0,0.4),inset_0_1px_0_rgba(255,255,255,0.12)]'
                    : 'text-zinc-400 hover:text-zinc-100'
                }`}
              >
                <Icon className="h-3.5 w-3.5" strokeWidth={1.8} />
                <span>{tab.label}</span>
                {tab.count != null && tab.count > 0 && (
                  <span
                    className={`ml-0.5 font-mono text-[10px] ${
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

        {/* Actions */}
        <div className="flex shrink-0 items-center gap-1 sm:gap-2">
          <button
            type="button"
            onClick={onOpenSearch}
            title="Search (⌘K)"
            className="flex h-9 items-center gap-2 rounded-full border border-white/[0.08] bg-white/[0.04] px-3 text-[13px] text-zinc-400 transition-colors hover:border-white/[0.16] hover:bg-white/[0.08] hover:text-zinc-100"
          >
            <Search className="h-3.5 w-3.5" strokeWidth={1.9} />
            <span className="hidden lg:inline">Search</span>
            <kbd className="hidden rounded border border-white/10 bg-black/40 px-1.5 py-0.5 font-mono text-[10px] text-zinc-500 lg:inline">
              ⌘K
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

      {/* Mobile Segmented Tabs */}
      <div className="no-scrollbar flex overflow-x-auto border-t border-white/[0.05] px-4 py-2 md:hidden">
        <nav aria-label="Mobile navigation" className="flex w-full items-center gap-1 rounded-full border border-white/[0.07] bg-[#111114]/90 p-1">
          {tabs.map((tab) => {
            const Icon = tab.icon;
            const active = activeTab === tab.id;
            return (
              <button
                key={tab.id}
                type="button"
                onClick={() => onTabChange(tab.id)}
                className={`flex flex-1 items-center justify-center gap-1.5 rounded-full px-3 py-1.5 text-[12px] font-medium whitespace-nowrap transition-all ${
                  active
                    ? 'bg-white/[0.12] text-white shadow-sm'
                    : 'text-zinc-400'
                }`}
              >
                <Icon className="h-3.5 w-3.5" strokeWidth={1.8} />
                <span>{tab.label}</span>
              </button>
            );
          })}
        </nav>
      </div>
    </header>
  );
}
