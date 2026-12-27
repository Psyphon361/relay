import { useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { ArrowUp, ChevronRight, Folder, FolderPlus, Loader2, RefreshCw, X } from 'lucide-react';
import { addAdminRoot, fetchAdminConfig, fetchAdminPeers, fetchHostFS, generatePairCode, pairPeer, removeAdminRoot, shutdownServer, unpairPeer, updateAdminSettings } from '../lib/api.ts';
import type { AdminConfig, AdminPeersResponse, HostFSListing, PairCodeResponse } from '../types.ts';

type SettingsTab = 'folders' | 'general' | 'devices';
interface SettingsModalProps {
  initialTab?: SettingsTab;
  onClose: () => void;
  onChanged: () => void | Promise<void>;
}

const panel = 'space-y-3 rounded-2xl border border-white/[0.08] bg-white/[0.025] p-4';
const field = 'min-w-0 w-full rounded-xl border border-white/[0.1] bg-black/30 px-3 py-2.5 text-sm text-zinc-100 placeholder:text-zinc-600 focus:border-sky-400/50 focus:outline-none disabled:opacity-50';
const button = 'inline-flex shrink-0 items-center justify-center gap-2 rounded-xl border border-white/[0.1] bg-white/[0.06] px-3 py-2 text-xs font-medium text-zinc-200 hover:bg-white/[0.12] disabled:opacity-40 disabled:cursor-not-allowed';
const dangerButton = 'inline-flex shrink-0 items-center justify-center gap-2 rounded-xl border border-rose-400/20 bg-rose-400/[0.06] px-3 py-2 text-xs font-medium text-rose-300 hover:bg-rose-400/10 disabled:opacity-40 disabled:cursor-not-allowed';
const primary = 'inline-flex shrink-0 items-center justify-center gap-2 rounded-xl bg-white px-3 py-2.5 text-xs font-semibold text-zinc-950 hover:bg-zinc-200 disabled:opacity-40 disabled:cursor-not-allowed';
const title = 'text-sm font-semibold text-zinc-100';

function errorMessage(error: unknown) {
  return error instanceof Error ? error.message : 'Unable to connect to Relay.';
}

export function SettingsModal({ initialTab = 'folders', onClose, onChanged }: SettingsModalProps) {
  const [tab, setTab] = useState<SettingsTab>(initialTab);
  const [config, setConfig] = useState<AdminConfig | null>(null);
  const [configLoading, setConfigLoading] = useState(true);
  const [configError, setConfigError] = useState('');
  const [busy, setBusy] = useState(false);
  const mutationLock = useRef(false);
  const configRequest = useRef(0);
  const fsRequest = useRef(0);
  const peerRequest = useRef(0);
  const closeRef = useRef<HTMLButtonElement>(null);
  const dialogRef = useRef<HTMLDivElement>(null);
  const [notice, setNotice] = useState('');
  const [mutationError, setMutationError] = useState('');
  const [listing, setListing] = useState<HostFSListing | null>(null);
  const [fsLoading, setFsLoading] = useState(false);
  const [fsError, setFsError] = useState('');
  const [manualPath, setManualPath] = useState('');
  const [nodeName, setNodeName] = useState('');
  const [readOnly, setReadOnly] = useState(false);
  const [pin, setPin] = useState('');
  const [clearPin, setClearPin] = useState(false);
  const [confirmShutdown, setConfirmShutdown] = useState(false);
  const [shutdownError, setShutdownError] = useState('');
  const [serverStopped, setServerStopped] = useState(false);
  const [peers, setPeers] = useState<AdminPeersResponse | null>(null);
  const [peersLoading, setPeersLoading] = useState(false);
  const [peersError, setPeersError] = useState('');
  const [pairCode, setPairCode] = useState<PairCodeResponse | null>(null);
  const [secondsLeft, setSecondsLeft] = useState(0);
  const [peerUrl, setPeerUrl] = useState('');
  const [enteredCode, setEnteredCode] = useState('');

  const loadConfig = async () => {
    const request = ++configRequest.current;
    setConfigLoading(true);
    setConfigError('');
    try {
      const result = await fetchAdminConfig();
      if (request !== configRequest.current) return;
      setConfig(result);
      setNodeName(result.nodeName);
      setReadOnly(result.readOnly);
    } catch (error) {
      if (request === configRequest.current) setConfigError(errorMessage(error));
    } finally {
      if (request === configRequest.current) setConfigLoading(false);
    }
  };
  const browse = async (path?: string) => {
    const request = ++fsRequest.current;
    setFsLoading(true);
    setFsError('');
    try {
      const result = await fetchHostFS(path);
      if (request === fsRequest.current) setListing(result);
    } catch (error) {
      if (request === fsRequest.current) setFsError(errorMessage(error));
    } finally {
      if (request === fsRequest.current) setFsLoading(false);
    }
  };
  const loadPeers = async () => {
    const request = ++peerRequest.current;
    setPeersLoading(true);
    setPeersError('');
    try {
      const result = await fetchAdminPeers();
      if (request === peerRequest.current) setPeers(result);
    } catch (error) {
      if (request === peerRequest.current) setPeersError(errorMessage(error));
    } finally {
      if (request === peerRequest.current) setPeersLoading(false);
    }
  };

  useEffect(() => {
    void loadConfig();
    return () => { configRequest.current++; };
  }, []);
  useEffect(() => {
    if (tab === 'folders') void browse();
    return () => { fsRequest.current++; };
  }, [tab]);
  useEffect(() => {
    if (tab === 'devices') void loadPeers();
    return () => { peerRequest.current++; };
  }, [tab]);
  useEffect(() => {
    const previousFocus = document.activeElement;
    const previousOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    closeRef.current?.focus();
    return () => {
      document.body.style.overflow = previousOverflow;
      if (previousFocus instanceof HTMLElement) previousFocus.focus();
    };
  }, []);
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !mutationLock.current) onClose();
      if (event.key !== 'Tab' || !dialogRef.current) return;
      const focusable = Array.from(dialogRef.current.querySelectorAll<HTMLElement>(
        'button:not(:disabled), input:not(:disabled), select:not(:disabled), [tabindex="0"]',
      ));
      const first = focusable[0];
      const last = focusable[focusable.length - 1];
      if (!first || !last) {
        event.preventDefault();
        dialogRef.current.focus();
      } else if (!focusable.includes(document.activeElement as HTMLElement) ||
        (event.shiftKey && document.activeElement === first) ||
        (!event.shiftKey && document.activeElement === last)) {
        event.preventDefault();
        (event.shiftKey ? last : first).focus();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose]);
  useEffect(() => {
    if (!pairCode) return;
    const update = () => setSecondsLeft(Math.max(0, Math.ceil((Date.parse(pairCode.expiresAt) - Date.now()) / 1000)));
    update();
    const timer = window.setInterval(update, 1000);
    return () => window.clearInterval(timer);
  }, [pairCode]);

  const mutate = async (operation: () => Promise<void>, success: string, changed = true) => {
    if (mutationLock.current) return;
    mutationLock.current = true;
    setBusy(true);
    setNotice('');
    setMutationError('');
    try {
      await operation();
      setNotice(success);
      if (changed) await onChanged();
    } catch (error) {
      setMutationError(errorMessage(error));
    } finally {
      mutationLock.current = false;
      setBusy(false);
    }
  };
  const addFolder = (path: string) => void mutate(async () => {
    setConfig(await addAdminRoot(path.trim()));
    setManualPath('');
  }, 'Folder added.');
  const saveGeneral = () => void mutate(async () => {
    const result = await updateAdminSettings({
      nodeName: nodeName.trim(),
      readOnly,
      ...(clearPin ? { clearPin: true } : pin ? { pin } : {}),
    });
    setConfig(result);
    setNodeName(result.nodeName);
    setReadOnly(result.readOnly);
    setPin('');
    setClearPin(false);
  }, 'Settings saved.');
  const stopServer = async () => {
    if (mutationLock.current || serverStopped) return;
    mutationLock.current = true;
    setBusy(true);
    setNotice('');
    setMutationError('');
    setShutdownError('');
    try {
      await shutdownServer();
      setServerStopped(true);
    } catch (error) {
      setShutdownError(errorMessage(error));
    } finally {
      mutationLock.current = false;
      setBusy(false);
    }
  };
  const pair = () => void mutate(async () => {
    setPeers(await pairPeer(peerUrl.trim(), enteredCode));
    setPeerUrl('');
    setEnteredCode('');
  }, 'Device paired.');

  const roots = config?.roots ?? [];
  const paired = peers ? (peers.paired ?? []) : (config?.peers ?? []);
  const discovered = peers?.discovered ?? [];
  const peerBusy = busy || peersLoading;

  return createPortal(
    <div ref={dialogRef} tabIndex={-1} className="fixed inset-0 z-50 flex items-center justify-center p-3 sm:p-5" role="dialog" aria-modal="true" aria-labelledby="settings-title">
      <div className="animate-fade-in absolute inset-0 bg-black/75 backdrop-blur-md" onClick={() => { if (!mutationLock.current) onClose(); }} />
      <div className="animate-scale-in relative flex max-h-[90dvh] w-full max-w-xl flex-col overflow-hidden rounded-3xl border border-white/[0.1] bg-[#111114] shadow-[0_32px_80px_-20px_rgba(0,0,0,0.9)]">
        <header className="flex items-center justify-between border-b border-white/[0.07] px-5 py-4">
          <div className="min-w-0">
            <h2 id="settings-title" className="text-base font-semibold text-white">Settings</h2>
            <p className="truncate text-xs text-zinc-500">{config?.nodeName || 'Manage this Relay host'}</p>
          </div>
          <button ref={closeRef} type="button" aria-label="Close settings" disabled={busy} onClick={onClose} className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full border border-white/[0.08] bg-white/[0.04] text-zinc-400 hover:bg-white/[0.1] hover:text-white disabled:opacity-40">
            <X className="h-4 w-4" />
          </button>
        </header>
        <nav aria-label="Settings sections" className="mx-4 mt-4 flex gap-1 rounded-xl border border-white/[0.06] bg-black/30 p-1 sm:mx-5">
          {(['folders', 'general', 'devices'] as const).map(id => (
            <button key={id} type="button" aria-pressed={tab === id} disabled={busy || serverStopped} onClick={() => { setTab(id); setNotice(''); setMutationError(''); setConfirmShutdown(false); setShutdownError(''); }} className={`flex-1 rounded-lg px-2 py-2 text-xs font-medium capitalize transition-colors ${tab === id ? 'bg-white/[0.12] text-white shadow-sm' : 'text-zinc-500 hover:text-zinc-200'}`}>
              {id}
            </button>
          ))}
        </nav>
        <div className="min-h-0 space-y-4 overflow-y-auto overscroll-contain p-4 sm:p-5">
          {mutationError && <p role="alert" className="rounded-xl border border-rose-400/20 bg-rose-400/10 px-3 py-2.5 text-xs text-rose-200">{mutationError}</p>}
          {notice && <p role="status" className="rounded-xl border border-emerald-400/20 bg-emerald-400/10 px-3 py-2.5 text-xs text-emerald-200">{notice}</p>}
          {configLoading && <p role="status" className="flex items-center gap-2 text-sm text-zinc-500"><Loader2 className="h-4 w-4 animate-spin" /> Loading settings…</p>}
          {configError && <div role="alert" className="flex items-center justify-between gap-3 text-xs text-rose-300"><span>{configError}</span><button type="button" className={button} onClick={loadConfig}>Retry</button></div>}
          {config && tab === 'folders' && (
            <>
              <section className={panel}>
                <h3 className={title}>Library folders</h3>
                {!roots.length && <p className="text-xs text-zinc-500">Add a folder to start building your library.</p>}
                <div className="divide-y divide-white/[0.06]">
                  {roots.map(root => (
                    <div key={root.id} className="flex items-center gap-3 py-2.5">
                      <Folder className="h-5 w-5 shrink-0 text-sky-400" />
                      <div className="min-w-0 flex-1">
                        <p className="truncate text-sm font-medium text-zinc-200">{root.name}</p>
                        <p className="break-all font-mono text-[11px] text-zinc-500">{root.path}</p>
                      </div>
                      <button type="button" className={button} disabled={busy} aria-label={`Remove ${root.name} from library`} onClick={() => void mutate(async () => {
                        setConfig(await removeAdminRoot(root.id));
                      }, 'Folder removed from library.')}>Remove</button>
                    </div>
                  ))}
                </div>
                <label className="block space-y-1.5 text-xs text-zinc-400">
                  <span>Upload folder</span>
                  <select className={field} value={config.uploadRootId ?? ''} disabled={busy} onChange={event => {
                    const uploadRootId = event.target.value;
                    void mutate(async () => {
                      setConfig(await updateAdminSettings({ uploadRootId }));
                    }, 'Upload folder updated.');
                  }}>
                    <option value="">Uploads disabled</option>
                    {roots.map(root => <option key={root.id} value={root.id}>{root.name}</option>)}
                  </select>
                </label>
              </section>
              <section className={panel}>
                <h3 className={title}>Add a folder</h3>
                <div className="flex flex-wrap gap-1.5">
                  <button type="button" className={button} disabled={busy} onClick={() => void browse()}>Browse host</button>
                  {(listing?.shortcuts ?? []).map(shortcut => <button type="button" key={shortcut.path} className={button} disabled={busy} onClick={() => void browse(shortcut.path)}>{shortcut.name}</button>)}
                </div>
                {fsError && <p role="alert" className="text-xs text-rose-300">Could not browse folders. {fsError}. You can enter a path below.</p>}
                {listing && (
                  <div className="overflow-hidden rounded-xl border border-white/[0.08] bg-black/20">
                    <div className="flex items-center gap-2 border-b border-white/[0.07] p-2">
                      <button type="button" className={button} aria-label="Parent folder" disabled={busy || !listing.current} onClick={() => void browse(listing.parent || undefined)}><ArrowUp className="h-4 w-4" /></button>
                      <p className="min-w-0 flex-1 break-all font-mono text-xs text-zinc-300">{listing.current || 'Drives'}</p>
                    </div>
                    <div className="max-h-44 overflow-y-auto">
                      {(listing.dirs ?? []).map(dir => (
                        <button type="button" key={dir.path} disabled={busy} onClick={() => void browse(dir.path)} className="flex w-full items-center gap-2 px-3 py-2 text-left text-sm text-zinc-300 hover:bg-white/[0.06]">
                          <Folder className="h-4 w-4 shrink-0 text-zinc-500" />
                          <span className="min-w-0 flex-1 truncate">{dir.name}</span>
                          {dir.hasChildren && <ChevronRight className="h-4 w-4 shrink-0 text-zinc-500" />}
                        </button>
                      ))}
                      {!listing.dirs?.length && !fsLoading && <p className="p-3 text-xs text-zinc-500">No subfolders.</p>}
                    </div>
                  </div>
                )}
                {fsLoading && <p role="status" className="flex items-center gap-2 text-xs text-zinc-500"><Loader2 className="h-3.5 w-3.5 animate-spin" /> Loading folders…</p>}
                <button type="button" className={primary} disabled={busy || fsLoading || !!fsError || !listing?.current} onClick={() => listing?.current && addFolder(listing.current)}><FolderPlus className="h-4 w-4" /> Add This Folder</button>
                <form className="space-y-1.5" onSubmit={event => { event.preventDefault(); if (manualPath.trim()) addFolder(manualPath); }}>
                  <label htmlFor="manual-folder" className="text-xs text-zinc-400">Or enter a folder path</label>
                  <div className="flex gap-2">
                    <input id="manual-folder" className={field} placeholder="Absolute path on this host" value={manualPath} disabled={busy} onChange={event => setManualPath(event.target.value)} />
                    <button type="submit" className={button} disabled={busy || !manualPath.trim()}>Add</button>
                  </div>
                </form>
              </section>
            </>
          )}
          {config && tab === 'general' && !serverStopped && (
            <form className="space-y-4" onSubmit={event => { event.preventDefault(); saveGeneral(); }}>
              <section className={panel}>
                <h3 className={title}>Host</h3>
                <label className="block space-y-1.5 text-xs text-zinc-400">
                  <span>Node Name</span>
                  <input className={field} value={nodeName} disabled={busy} onChange={event => setNodeName(event.target.value)} required />
                </label>
                <div className="flex items-center justify-between gap-3">
                  <div>
                    <p className="text-sm text-zinc-200">Read-only mode</p>
                    <p className="text-xs text-zinc-500">Disable uploads to this host.</p>
                  </div>
                  <button type="button" role="switch" aria-checked={readOnly} aria-label="Read-only mode" disabled={busy} onClick={() => setReadOnly(!readOnly)} className={`relative h-6 w-11 shrink-0 rounded-full transition-colors ${readOnly ? 'bg-sky-500' : 'bg-zinc-700'}`}>
                    <span className={`absolute left-0.5 top-0.5 h-5 w-5 rounded-full bg-white shadow transition-transform ${readOnly ? 'translate-x-5' : ''}`} />
                  </button>
                </div>
              </section>
              <section className={panel}>
                <h3 className={title}>Access PIN</h3>
                <p className="text-xs text-zinc-400">{config.hasPin ? 'PIN protection is enabled.' : 'PIN protection is disabled.'}</p>
                <label className="block space-y-1.5 text-xs text-zinc-400">
                  <span>{config.hasPin ? 'Change PIN' : 'Set PIN'}</span>
                  <input className={field} type="password" inputMode="numeric" autoComplete="new-password" pattern="[0-9]{4,}" placeholder="At least four digits" value={pin} disabled={busy || clearPin} onChange={event => setPin(event.target.value)} />
                </label>
                {config.hasPin && <label className="flex items-center gap-2 text-sm text-zinc-300"><input type="checkbox" checked={clearPin} disabled={busy} onChange={event => { setClearPin(event.target.checked); setPin(''); }} /> Clear PIN protection</label>}
                <p className="text-xs text-zinc-500">Changing or clearing the PIN signs out existing sessions.</p>
              </section>
              <button className={primary} type="submit" disabled={busy || !nodeName.trim() || (!!pin && !/^[0-9]{4,}$/.test(pin))}>Save</button>
            </form>
          )}
          {config && tab === 'general' && (
            <section className="space-y-3 rounded-2xl border border-rose-400/15 bg-white/[0.025] p-4">
              {serverStopped ? (
                <p role="status" className="text-sm text-zinc-300">Relay server stopped. You can close this tab.</p>
              ) : (
                <>
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <div className="min-w-0 flex-1">
                      <h3 className={title}>Relay server</h3>
                      <p id="shutdown-description" className="text-xs text-zinc-500">{confirmShutdown ? 'Stop sharing and disconnect all devices?' : 'Stop Relay on this host.'}</p>
                    </div>
                    <div className="flex items-center gap-2">
                      {confirmShutdown && <button type="button" className={button} disabled={busy} onClick={() => { setConfirmShutdown(false); setShutdownError(''); }}>Cancel</button>}
                      <button type="button" aria-describedby="shutdown-description" disabled={busy} className={dangerButton} onClick={() => {
                        if (confirmShutdown) void stopServer();
                        else setConfirmShutdown(true);
                      }}>{confirmShutdown ? 'Confirm Stop' : 'Stop Relay Server'}</button>
                    </div>
                  </div>
                  {shutdownError && <p role="alert" className="text-xs text-rose-300">Could not stop Relay. {shutdownError}</p>}
                </>
              )}
            </section>
          )}
          {config && tab === 'devices' && (
            <>
              <section className={panel}>
                <div className="flex items-center justify-between gap-2">
                  <h3 className={title}>Paired Devices</h3>
                  <button type="button" className={button} disabled={peerBusy} onClick={loadPeers}><RefreshCw className={`h-3.5 w-3.5 ${peersLoading ? 'animate-spin' : ''}`} /> Refresh</button>
                </div>
                {peersError && <p role="alert" className="text-xs text-rose-300">{peersError}</p>}
                {!paired.length && <p className="text-xs text-zinc-500">{peersLoading ? 'Loading devices…' : 'No paired devices yet.'}</p>}
                {paired.map(peer => (
                  <div key={peer.id} className="flex items-center gap-3 border-t border-white/[0.06] pt-3">
                    <span className={`h-2 w-2 shrink-0 rounded-full ${peer.online ? 'bg-emerald-400' : 'bg-zinc-600'}`} />
                    <div className="min-w-0 flex-1">
                      <p className="truncate text-sm text-zinc-200">{peer.name}</p>
                      <p className="break-all font-mono text-[11px] text-zinc-500">{peer.baseUrl} · {peer.online ? 'Online' : 'Offline'}</p>
                    </div>
                    <button type="button" className={button} disabled={peerBusy} onClick={() => void mutate(async () => {
                      setPeers(await unpairPeer(peer.id));
                    }, 'Device unpaired.')}>Unpair</button>
                  </div>
                ))}
              </section>
              <section className={panel}>
                <h3 className={title}>Pair from another device</h3>
                <p className="text-xs text-zinc-400">Generate a code and enter it on the other Relay host within five minutes.</p>
                {pairCode && (secondsLeft > 0 ? (
                  <div className="rounded-xl bg-black/30 p-3 text-center">
                    <p className="font-mono text-3xl tracking-[0.25em] text-white">{pairCode.code}</p>
                    <p className="mt-1 text-xs text-zinc-500">Expires in {Math.floor(secondsLeft / 60)}:{String(secondsLeft % 60).padStart(2, '0')}</p>
                  </div>
                ) : <p className="text-xs text-zinc-400">Pairing code expired.</p>)}
                <button type="button" className={button} disabled={busy} onClick={() => void mutate(async () => {
                  setPairCode(await generatePairCode());
                }, 'Pairing code generated.', false)}>{pairCode ? 'Generate New 6-Digit Code' : 'Generate 6-Digit Code'}</button>
              </section>
              <section className={panel}>
                <h3 className={title}>Pair Another Device</h3>
                <p className="text-xs text-zinc-500">Discovered on Wi-Fi</p>
                {discovered.length > 0 && <div className="space-y-1.5">
                  {discovered.map(peer => (
                    <button key={peer.id} type="button" disabled={peerBusy} onClick={() => setPeerUrl(peer.baseUrl)} className={`flex w-full min-w-0 items-center gap-2 rounded-xl border px-3 py-2 text-left ${peerUrl === peer.baseUrl ? 'border-sky-400/40 bg-sky-400/10' : 'border-white/[0.08] hover:bg-white/[0.06]'}`}>
                      <span className="h-2 w-2 shrink-0 rounded-full bg-emerald-400" />
                      <span className="min-w-0 flex-1">
                        <span className="block truncate text-xs text-zinc-200">{peer.name}</span>
                        <span className="block break-all font-mono text-[11px] text-zinc-500">{peer.baseUrl}</span>
                      </span>
                      <ChevronRight className="h-4 w-4 shrink-0 text-zinc-500" />
                    </button>
                  ))}
                </div>}
                {!discovered.length && <p className="text-xs text-zinc-500">{peersLoading ? 'Discovering devices…' : 'No devices discovered. Enter a Relay host address manually.'}</p>}
                <form className="space-y-3" onSubmit={event => { event.preventDefault(); if (!peerBusy) pair(); }}>
                  <label className="block space-y-1.5 text-xs text-zinc-400">
                    <span>Device address</span>
                    <input className={field} type="url" value={peerUrl} placeholder="http://192.168.1.50:8080" required disabled={peerBusy} onChange={event => setPeerUrl(event.target.value)} />
                  </label>
                  <label className="block space-y-1.5 text-xs text-zinc-400">
                    <span>Pairing code</span>
                    <input className={field} inputMode="numeric" autoComplete="one-time-code" pattern="[0-9]{6}" maxLength={6} value={enteredCode} required placeholder="6-digit code" disabled={peerBusy} onChange={event => setEnteredCode(event.target.value.replace(/[^0-9]/g, '').slice(0, 6))} />
                  </label>
                  <button type="submit" className={primary} disabled={peerBusy || !peerUrl.trim() || enteredCode.length !== 6}>Pair device</button>
                </form>
              </section>
            </>
          )}
          {busy && <p role="status" className="flex items-center gap-2 text-xs text-zinc-500"><Loader2 className="h-3.5 w-3.5 animate-spin" /> Working…</p>}
        </div>
      </div>
    </div>,
    document.body,
  );
}
