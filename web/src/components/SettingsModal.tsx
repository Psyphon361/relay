import { useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { FolderOpen, Loader2, MonitorSmartphone, SlidersHorizontal, X } from 'lucide-react';
import { ApiError, addAdminRoot, changePeerAddress, fetchAdminConfig, fetchAdminPeers, fetchHostFS, generatePairCode, pairPeer, removeAdminRoot, shutdownServer, unpairPeer, updateAdminSettings } from '../lib/api.ts';
import type { AdminConfig, AdminPeersResponse, HostFSListing, InfoResponse, PairCodeResponse } from '../types.ts';
import { DevicesSection } from './settings/DevicesSection.tsx';
import { ConnectCard, GeneralForm, ServerCard } from './settings/GeneralSection.tsx';
import { LibrarySection } from './settings/LibrarySection.tsx';
import { button, dangerButton, primary } from './settings/styles.ts';

type SettingsTab = 'folders' | 'general' | 'devices';
interface SettingsModalProps {
  info: InfoResponse;
  initialTab?: SettingsTab;
  onClose: (serverStopped: boolean) => void;
  onChanged: () => void | Promise<void>;
}

const sections = [
  { id: 'folders', label: 'Library', description: 'Shared and upload folders', icon: FolderOpen },
  { id: 'general', label: 'General', description: 'Name, PIN and server', icon: SlidersHorizontal },
  { id: 'devices', label: 'Devices', description: 'Pair other Relay hosts', icon: MonitorSmartphone },
] as const;
const generalFormId = 'settings-general-form';

const errorMessages: Record<string, string> = {
  peer_outdated: 'That device runs an older Relay. Update Relay on it, then try again.',
  code_mismatch: 'That code does not belong to the device at this address. Check the code and the address.',
  invalid_code: 'That code has expired or was already used. Generate a new one on the other device.',
  invalid_address: 'Enter an address such as http://192.168.1.50:8080.',
  wrong_device: 'The device at that address is not the one you paired with. If it is the right device, pair with it again.',
  address_failed: 'Could not reach the device at that address. Check the address and that Relay is running there.',
  pairing_failed: 'Could not pair with that device. Check its address and that Relay is running on it.',
};

function errorMessage(error: unknown) {
  if (error instanceof ApiError && error.code && error.code in errorMessages) return errorMessages[error.code];
  return error instanceof Error ? error.message : 'Unable to connect to Relay.';
}

export function SettingsModal({ info, initialTab = 'folders', onClose, onChanged }: SettingsModalProps) {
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
  const [confirmClose, setConfirmClose] = useState(false);

  const dirty = !!config && (nodeName !== config.nodeName || readOnly !== config.readOnly || pin !== '' || clearPin);
  // Derived, so saving or reverting the edits withdraws the question.
  const askingDiscard = confirmClose && dirty && !serverStopped;

  useEffect(() => {
    if (!dirty) setConfirmClose(false);
  }, [dirty]);

  const switchTab =(next: SettingsTab) => {
    setTab(next);
    setNotice('');
    setMutationError('');
    setConfirmShutdown(false);
    setShutdownError('');
    setConfirmClose(false);
  };
  const requestClose = () => {
    if (mutationLock.current) return;
    if (!dirty || serverStopped) {
      onClose(serverStopped);
      return;
    }
    if (tab !== 'general') switchTab('general');
    setConfirmClose(true);
  };
  const keepEditing = () => {
    setConfirmClose(false);
    closeRef.current?.focus();
  };

  // Success messages clear themselves so they don't sit over the content on phones.
  useEffect(() => {
    if (!notice) return;
    const timer = window.setTimeout(() => setNotice(''), 4000);
    return () => window.clearTimeout(timer);
  }, [notice]);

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
      if (event.key === 'Escape') {
        if (askingDiscard) keepEditing();
        else requestClose();
      }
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
  });
  useEffect(() => {
    if (!pairCode) return;
    const update = () => setSecondsLeft(Math.max(0, Math.ceil((Date.parse(pairCode.expiresAt) - Date.now()) / 1000)));
    update();
    const timer = window.setInterval(update, 1000);
    return () => window.clearInterval(timer);
  }, [pairCode]);

  const mutate = async (operation: () => Promise<void>, success: string, changed = true) => {
    if (mutationLock.current) return false;
    mutationLock.current = true;
    setBusy(true);
    setNotice('');
    setMutationError('');
    try {
      await operation();
      setNotice(success);
      if (changed) await onChanged();
      return true;
    } catch (error) {
      setMutationError(errorMessage(error));
      return false;
    } finally {
      mutationLock.current = false;
      setBusy(false);
    }
  };
  const addFolder = (path: string) => void mutate(async () => {
    setConfig(await addAdminRoot(path.trim()));
    setManualPath('');
  }, 'Folder added.');
  const removeFolder = (id: string) => void mutate(async () => {
    setConfig(await removeAdminRoot(id));
  }, 'Folder removed from library.');
  const changeUploadRoot = (uploadRootId: string) => void mutate(async () => {
    setConfig(await updateAdminSettings({ uploadRootId }));
  }, 'Upload folder updated.');
  const changeUploadParallel = (uploadParallel: number) => void mutate(async () => {
    setConfig(await updateAdminSettings({ uploadParallel }));
  }, 'Upload setting updated.');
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
  const discardGeneral = () => {
    if (!config) return;
    setNodeName(config.nodeName);
    setReadOnly(config.readOnly);
    setPin('');
    setClearPin(false);
  };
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
  const unpair = (id: string) => void mutate(async () => {
    setPeers(await unpairPeer(id));
  }, 'Device removed.');
  const changeAddress = (id: string, baseUrl: string) => mutate(async () => {
    setPeers(await changePeerAddress(id, baseUrl.trim()));
  }, 'Address changed.');
  const generateCode = () => void mutate(async () => {
    setPairCode(await generatePairCode());
  }, 'Pairing code generated.', false);
  const pair = () => void mutate(async () => {
    setPeers(await pairPeer(peerUrl.trim(), enteredCode));
    setPeerUrl('');
    setEnteredCode('');
  }, 'Device paired.');

  const paired = peers ? (peers.paired ?? []) : (config?.peers ?? []);
  const discovered = peers?.discovered ?? [];
  const activeSection = sections.find(section => section.id === tab) ?? sections[0];

  return createPortal(
    <div ref={dialogRef} tabIndex={-1} className="fixed inset-0 z-50 flex items-center justify-center md:p-5" role="dialog" aria-modal="true" aria-labelledby="settings-title">
      <div className="animate-fade-in absolute inset-0 bg-black/75 backdrop-blur-md" onClick={requestClose} />
      <div className="animate-scale-in relative flex h-dvh w-full flex-col overflow-hidden bg-[#111114] md:h-[min(780px,90dvh)] md:max-w-6xl md:flex-row md:rounded-3xl md:border md:border-white/[0.1] md:shadow-[0_32px_80px_-20px_rgba(0,0,0,0.9)]">
        <button ref={closeRef} type="button" aria-label="Close settings" disabled={busy} onClick={requestClose} className="absolute right-3 top-3 z-10 flex h-8 w-8 items-center justify-center rounded-full border border-white/[0.08] bg-white/[0.04] text-zinc-400 hover:bg-white/[0.1] hover:text-white focus-visible:outline-2 focus-visible:outline-sky-400/70 disabled:opacity-40">
          <X className="h-4 w-4" />
        </button>
        <div className="shrink-0 border-b border-white/[0.07] md:flex md:w-64 md:flex-col md:overflow-y-auto md:border-b-0 md:border-r md:bg-black/20">
          <header className="min-w-0 py-3 pl-4 pr-14 md:px-5 md:py-5">
            <h2 id="settings-title" className="text-base font-semibold text-white">Settings</h2>
            <p className="truncate text-xs text-zinc-500">{config?.nodeName || 'Manage this Relay host'}</p>
          </header>
          <nav aria-label="Settings sections" className="mx-3 mb-3 grid grid-cols-3 gap-1 rounded-xl border border-white/[0.06] bg-black/30 p-1 md:flex md:flex-col md:border-0 md:bg-transparent md:p-0">
            {sections.map(({ id, label, description, icon: Icon }) => (
              <button key={id} type="button" aria-pressed={tab === id} disabled={busy || serverStopped} onClick={() => switchTab(id)} className={`flex min-w-0 items-center justify-center gap-2 rounded-lg px-2 py-2 text-left transition-colors focus-visible:outline-2 focus-visible:outline-sky-400/70 md:justify-start md:gap-3 md:rounded-xl md:px-3 md:py-2.5 ${tab === id ? 'bg-white/[0.12] text-white shadow-sm md:bg-white/[0.08]' : 'text-zinc-500 hover:text-zinc-200 md:hover:bg-white/[0.04]'}`}>
                <Icon className={`hidden h-4 w-4 shrink-0 min-[400px]:block ${tab === id ? 'text-sky-400' : ''}`} />
                <span className="min-w-0">
                  <span className="block truncate text-xs font-medium md:text-sm">{label}</span>
                  <span className="hidden text-[11px] text-zinc-500 md:block">{description}</span>
                </span>
              </button>
            ))}
          </nav>
        </div>

        <div className="flex min-h-0 min-w-0 flex-1 flex-col">
          {/* Status never moves the content below: it floats over it on phones and sits in a fixed-height header from md up. */}
          <div className="relative z-10 shrink-0 md:z-auto md:flex md:h-16 md:items-center md:justify-between md:gap-3 md:border-b md:border-white/[0.07] md:pl-5 md:pr-14">
            <h3 className="sr-only shrink-0 text-base font-semibold text-white md:not-sr-only">{activeSection.label}</h3>
            <div className="pointer-events-none absolute inset-x-0 top-0 flex items-start justify-center gap-2 px-4 pt-2 text-xs md:static md:max-h-12 md:min-w-0 md:items-center md:justify-end md:overflow-y-auto md:p-0">
              {busy && <span role="status" className="flex shrink-0 items-center gap-2 rounded-lg bg-[#1c1c20] px-2.5 py-1.5 text-zinc-400 shadow-lg md:bg-transparent md:p-0 md:text-zinc-500 md:shadow-none"><Loader2 className="h-3.5 w-3.5 animate-spin" /> <span className={notice || mutationError ? 'sr-only' : ''}>Working…</span></span>}
              {mutationError && (
                <div className="pointer-events-auto flex max-h-24 min-w-0 items-start gap-1.5 overflow-y-auto rounded-lg border border-rose-400/20 bg-[#2a171c] px-2.5 py-1.5 text-rose-200 shadow-lg md:max-h-12 md:self-start md:bg-rose-400/10 md:shadow-none">
                  <p role="alert" className="min-w-0 break-words">{mutationError}</p>
                  <button type="button" aria-label="Dismiss error" className="shrink-0 rounded opacity-70 hover:opacity-100" onClick={() => setMutationError('')}><X className="h-3.5 w-3.5" /></button>
                </div>
              )}
              {notice && <p role="status" className="min-w-0 rounded-lg border border-emerald-400/20 bg-[#12261f] px-2.5 py-1.5 text-emerald-200 shadow-lg md:bg-emerald-400/10 md:shadow-none">{notice}</p>}
            </div>
          </div>

          <div className="min-h-0 flex-1 space-y-4 overflow-y-auto overscroll-contain p-4 pb-[max(1rem,env(safe-area-inset-bottom))] md:p-5">
            {configLoading && <p role="status" className="flex items-center gap-2 text-sm text-zinc-500"><Loader2 className="h-4 w-4 animate-spin" /> Loading settings…</p>}
            {configError && <div role="alert" className="flex items-center justify-between gap-3 text-xs text-rose-300"><span className="min-w-0 break-words">{configError}</span><button type="button" className={button} onClick={loadConfig}>Retry</button></div>}
            {config && tab === 'folders' && (
              <LibrarySection
                config={config}
                busy={busy}
                listing={listing}
                fsLoading={fsLoading}
                fsError={fsError}
                manualPath={manualPath}
                onManualPathChange={setManualPath}
                onBrowse={path => void browse(path)}
                onAddFolder={addFolder}
                onRemoveFolder={removeFolder}
                onUploadRootChange={changeUploadRoot}
                onUploadParallelChange={changeUploadParallel}
              />
            )}
            {config && tab === 'general' && !serverStopped && (
              <GeneralForm
                id={generalFormId}
                busy={busy}
                hasPin={config.hasPin}
                nodeName={nodeName}
                readOnly={readOnly}
                pin={pin}
                clearPin={clearPin}
                onNodeNameChange={setNodeName}
                onReadOnlyChange={setReadOnly}
                onPinChange={setPin}
                onClearPinChange={checked => { setClearPin(checked); setPin(''); }}
                onSubmit={saveGeneral}
              />
            )}
            {config && tab === 'general' && !serverStopped && <ConnectCard info={info} />}
            {config && tab === 'general' && (
              <ServerCard
                busy={busy}
                stopped={serverStopped}
                confirming={confirmShutdown}
                error={shutdownError}
                onRequestStop={() => setConfirmShutdown(true)}
                onCancel={() => { setConfirmShutdown(false); setShutdownError(''); }}
                onConfirm={() => void stopServer()}
              />
            )}
            {config && tab === 'devices' && (
              <DevicesSection
                busy={busy}
                paired={paired}
                discovered={discovered}
                peersLoading={peersLoading}
                peersError={peersError}
                pairCode={pairCode}
                secondsLeft={secondsLeft}
                peerUrl={peerUrl}
                enteredCode={enteredCode}
                onRefresh={loadPeers}
                onUnpair={unpair}
                onChangeAddress={changeAddress}
                onGenerateCode={generateCode}
                onPeerUrlChange={setPeerUrl}
                onCodeChange={setEnteredCode}
                onPair={pair}
              />
            )}
          </div>

          {config && tab === 'general' && !serverStopped && (
            <footer className="flex shrink-0 flex-wrap items-center justify-end gap-2 border-t border-white/[0.07] px-4 py-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] md:px-5">
              <p role="status" className="mr-auto flex items-center gap-2 text-xs text-amber-200">
                {dirty && <><span className="h-1.5 w-1.5 rounded-full bg-amber-300" /> {askingDiscard ? 'Discard changes?' : 'Unsaved changes'}</>}
              </p>
              {askingDiscard ? (
                <>
                  <button key="keep" type="button" autoFocus className={button} onClick={keepEditing}>Keep editing</button>
                  <button key="confirm-discard" type="button" className={dangerButton} onClick={() => onClose(false)}>Discard</button>
                </>
              ) : (
                <>
                  <button key="revert" type="button" className={button} disabled={busy || !dirty} onClick={discardGeneral}>Discard</button>
                  <button key="save" type="submit" form={generalFormId} className={primary} disabled={busy || !dirty || !nodeName.trim() || (!!pin && !/^[0-9]{4,}$/.test(pin))}>Save</button>
                </>
              )}
            </footer>
          )}
        </div>
      </div>
    </div>,
    document.body,
  );
}
