import { useEffect, useRef, useState } from 'react';
import { ArrowUp, Check, ChevronRight, Folder, FolderPlus, Loader2 } from 'lucide-react';
import type { AdminConfig, HostFSListing } from '../../types.ts';
import { breadcrumbs, isWindowsPath, pathKey } from './paths.ts';
import { button, card, dangerButton, field, primary, title } from './styles.ts';

interface LibrarySectionProps {
  config: AdminConfig;
  busy: boolean;
  listing: HostFSListing | null;
  fsLoading: boolean;
  fsError: string;
  manualPath: string;
  onManualPathChange: (path: string) => void;
  onBrowse: (path?: string) => void;
  onAddFolder: (path: string) => void;
  onRemoveFolder: (id: string) => void;
  onUploadRootChange: (id: string) => void;
  onUploadParallelChange: (count: number) => void;
}

export function LibrarySection({ config, busy, listing, fsLoading, fsError, manualPath, onManualPathChange, onBrowse, onAddFolder, onRemoveFolder, onUploadRootChange, onUploadParallelChange }: LibrarySectionProps) {
  const [confirmRemove, setConfirmRemove] = useState('');
  const crumbsRef = useRef<HTMLDivElement>(null);
  const roots = config.roots ?? [];
  const shared = new Set(roots.map(root => pathKey(root.path)));
  const current = listing?.current ?? '';
  const crumbs = breadcrumbs(current);
  const shortcuts = listing?.shortcuts ?? [];
  const windows = isWindowsPath(current || shortcuts[0]?.path || '');
  const currentShared = !!current && shared.has(pathKey(current));

  // Keep the deepest folder of a long path in view.
  useEffect(() => {
    if (crumbsRef.current) crumbsRef.current.scrollLeft = crumbsRef.current.scrollWidth;
  }, [current]);

  return (
    <div className="grid grid-cols-1 gap-4 lg:h-full lg:min-h-[27rem] lg:grid-cols-2 lg:grid-rows-1">
      <section className={`${card} flex flex-col gap-3 lg:min-h-0`}>
        <div className="flex items-center justify-between gap-2">
          <h4 className={title}>Shared folders</h4>
          <span className="text-xs text-zinc-500">{roots.length}</span>
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto">
          {!roots.length && <p className="rounded-xl border border-dashed border-white/[0.1] p-4 text-xs text-zinc-500">Add a folder to start building your library.</p>}
          <ul className="divide-y divide-white/[0.06]">
            {roots.map(root => {
              const confirming = confirmRemove === root.id;
              return (
                <li key={root.id} className="flex flex-wrap items-center justify-end gap-x-3 gap-y-2 py-3">
                  <div className="flex min-w-[10rem] flex-1 items-start gap-3">
                    <Folder className="mt-0.5 h-5 w-5 shrink-0 text-sky-400" />
                    <div className="min-w-0 flex-1">
                      <p className="break-words text-sm font-medium text-zinc-200">{root.name}</p>
                      <p className="break-all font-mono text-[11px] text-zinc-500">{root.path}</p>
                      {root.id === config.uploadRootId && <p className="mt-1 text-[11px] text-sky-300">Receives uploads</p>}
                    </div>
                  </div>
                  <div className="flex items-center gap-2">
                    {/* Cancel follows, so it lands where "Remove" was and a double-click cannot confirm. */}
                    <button type="button" className={confirming ? dangerButton : button} disabled={busy} aria-label={confirming ? `Confirm: remove ${root.name} from library` : `Remove ${root.name} from library`} onClick={() => {
                      if (!confirming) {
                        setConfirmRemove(root.id);
                        return;
                      }
                      setConfirmRemove('');
                      onRemoveFolder(root.id);
                    }}>{confirming ? 'Confirm remove' : 'Remove'}</button>
                    {confirming && <button type="button" className={button} disabled={busy} onClick={event => {
                      (event.currentTarget.previousElementSibling as HTMLElement | null)?.focus();
                      setConfirmRemove('');
                    }}>Cancel</button>}
                  </div>
                  {confirming && <p role="status" className="w-full text-right text-[11px] text-zinc-400">Stops sharing this folder. Files stay on disk.</p>}
                </li>
              );
            })}
          </ul>
        </div>
        <label className="block space-y-1.5 border-t border-white/[0.07] pt-3 text-xs text-zinc-400">
          <span>Upload folder</span>
          <select className={field} value={config.uploadRootId ?? ''} disabled={busy} onChange={event => onUploadRootChange(event.target.value)}>
            <option value="">Uploads disabled</option>
            {roots.map(root => <option key={root.id} value={root.id}>{root.name}</option>)}
          </select>
        </label>
        <label className="block space-y-1.5 text-xs text-zinc-400">
          <span>Files uploaded at the same time</span>
          <select className={field} value={config.uploadParallel} disabled={busy || !config.uploadRootId} onChange={event => onUploadParallelChange(Number(event.target.value))}>
            {[1, 2, 3, 4, 5].map(count => <option key={count} value={count}>{count === 3 ? '3 (default)' : count}</option>)}
          </select>
          <span className="block text-[11px] text-zinc-500">For each device. Files over 50 MB are sent one at a time.</span>
        </label>
      </section>

      <section className={`${card} flex flex-col gap-3 lg:min-h-0`}>
        <h4 className={title}>Add a folder</h4>
        {shortcuts.length > 0 && (
          <div className="flex flex-wrap gap-1.5">
            {shortcuts.map(shortcut => {
              const active = !!current && pathKey(shortcut.path) === pathKey(current);
              return <button type="button" key={shortcut.path} aria-pressed={active} className={`${button} ${active ? '!border-sky-400/40 !bg-sky-400/15 !text-sky-200' : ''}`} disabled={busy} onClick={() => onBrowse(shortcut.path)}>{shortcut.name}</button>;
            })}
          </div>
        )}
        {fsError && (
          <div role="alert" className="flex items-center justify-between gap-3 text-xs text-rose-300">
            <span className="min-w-0 break-words">Could not browse folders. {fsError}. You can enter a path below.</span>
            <button type="button" className={button} disabled={busy} onClick={() => onBrowse()}>Retry</button>
          </div>
        )}
        <div className="flex h-72 flex-col overflow-hidden rounded-xl border border-white/[0.08] bg-black/20 lg:h-auto lg:min-h-0 lg:flex-1">
          <div className="flex items-center gap-2 border-b border-white/[0.07] p-2">
            <button type="button" className={button} aria-label="Parent folder" disabled={busy || !current} onClick={() => onBrowse(listing?.parent || undefined)}><ArrowUp className="h-4 w-4" /></button>
            <div ref={crumbsRef} aria-label="Current path" role="group" className="no-scrollbar flex min-w-0 flex-1 items-center gap-0.5 overflow-x-auto py-1 font-mono text-xs">
              {listing && (windows || !current) && (
                <button type="button" disabled={busy || !current} onClick={() => onBrowse()} className={`shrink-0 rounded-md px-1.5 py-1 ${current ? 'text-zinc-400 hover:bg-white/[0.08] hover:text-zinc-100' : 'text-zinc-100'}`}>Drives</button>
              )}
              {crumbs.map((crumb, index) => {
                const last = index === crumbs.length - 1;
                return (
                  <span key={crumb.path} className="flex shrink-0 items-center gap-0.5">
                    {(index > 0 || windows) && <ChevronRight className="h-3 w-3 text-zinc-600" />}
                    <button type="button" aria-current={last ? 'location' : undefined} disabled={busy} onClick={() => onBrowse(crumb.path)} className={`whitespace-nowrap rounded-md px-1.5 py-1 hover:bg-white/[0.08] ${last ? 'text-zinc-100' : 'text-zinc-400 hover:text-zinc-100'}`}>{crumb.label}</button>
                  </span>
                );
              })}
            </div>
            {fsLoading && <span role="status" aria-label="Loading folders" className="shrink-0"><Loader2 className="h-4 w-4 animate-spin text-zinc-500" /></span>}
          </div>
          <div className="min-h-0 flex-1 overflow-y-auto">
            {(listing?.dirs ?? []).map(dir => (
              <button type="button" key={dir.path} disabled={busy} onClick={() => onBrowse(dir.path)} className="flex w-full items-center gap-2 px-3 py-2 text-left text-sm text-zinc-300 hover:bg-white/[0.06]">
                <Folder className={`h-4 w-4 shrink-0 ${shared.has(pathKey(dir.path)) ? 'text-sky-400' : 'text-zinc-500'}`} />
                <span className="min-w-0 flex-1 truncate">{dir.name}</span>
                {shared.has(pathKey(dir.path)) && <span className="shrink-0 rounded-full bg-sky-400/10 px-2 py-0.5 text-[10px] font-medium text-sky-300">Shared</span>}
                {dir.hasChildren && <ChevronRight className="h-4 w-4 shrink-0 text-zinc-500" />}
              </button>
            ))}
            {listing && !listing.dirs?.length && !fsLoading && <p className="p-3 text-xs text-zinc-500">No subfolders.</p>}
            {!listing && fsLoading && <p className="p-3 text-xs text-zinc-500">Loading folders…</p>}
          </div>
        </div>
        <button type="button" className={primary} disabled={busy || fsLoading || !!fsError || !current || currentShared} onClick={() => current && onAddFolder(current)}>
          {currentShared ? <><Check className="h-4 w-4" /> Already shared</> : <><FolderPlus className="h-4 w-4" /> Add this folder</>}
        </button>
        <form className="space-y-1.5" onSubmit={event => { event.preventDefault(); if (manualPath.trim()) onAddFolder(manualPath); }}>
          <label htmlFor="manual-folder" className="text-xs text-zinc-400">Or enter a folder path</label>
          <div className="flex gap-2">
            <input id="manual-folder" className={field} placeholder="Absolute path on this host" value={manualPath} disabled={busy} onChange={event => onManualPathChange(event.target.value)} />
            <button type="submit" className={button} disabled={busy || !manualPath.trim()}>Add</button>
          </div>
        </form>
      </section>
    </div>
  );
}
