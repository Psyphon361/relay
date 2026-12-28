import { ArrowDownLeft, ArrowUpRight, ChevronRight, MonitorSmartphone, RefreshCw } from 'lucide-react';
import type { DiscoveredPeer, PairCodeResponse, PeerSummary } from '../../types.ts';
import { button, card, field, primary, title } from './styles.ts';

interface DevicesSectionProps {
  busy: boolean;
  paired: PeerSummary[];
  discovered: DiscoveredPeer[];
  peersLoading: boolean;
  peersError: string;
  pairCode: PairCodeResponse | null;
  secondsLeft: number;
  peerUrl: string;
  enteredCode: string;
  onRefresh: () => void;
  onUnpair: (id: string) => void;
  onGenerateCode: () => void;
  onPeerUrlChange: (value: string) => void;
  onCodeChange: (value: string) => void;
  onPair: () => void;
}

export function DevicesSection({ busy, paired, discovered, peersLoading, peersError, pairCode, secondsLeft, peerUrl, enteredCode, onRefresh, onUnpair, onGenerateCode, onPeerUrlChange, onCodeChange, onPair }: DevicesSectionProps) {
  const peerBusy = busy || peersLoading;

  return (
    <div className="grid grid-cols-1 items-start gap-4 lg:grid-cols-2">
      <section className={`${card} space-y-3`}>
        <div className="flex items-center justify-between gap-2">
          <h4 className={title}>Paired devices</h4>
          <button type="button" className={button} disabled={peerBusy} onClick={onRefresh}><RefreshCw className={`h-3.5 w-3.5 ${peersLoading ? 'animate-spin' : ''}`} /> Refresh</button>
        </div>
        {peersError && <p role="alert" className="break-words text-xs text-rose-300">{peersError}</p>}
        {!paired.length && (
          <div className="rounded-xl border border-dashed border-white/[0.1] p-6 text-center">
            <MonitorSmartphone className="mx-auto mb-2 h-6 w-6 text-zinc-600" />
            <p className="text-xs text-zinc-500">{peersLoading ? 'Loading devices…' : 'No paired devices yet.'}</p>
          </div>
        )}
        <ul className="divide-y divide-white/[0.06]">
          {paired.map(peer => (
            <li key={peer.id} className="flex items-center gap-3 py-3">
              <span className={`h-2 w-2 shrink-0 rounded-full ${peer.online ? 'bg-emerald-400' : 'bg-zinc-600'}`} />
              <div className="min-w-0 flex-1">
                <p className="truncate text-sm text-zinc-200">{peer.name}</p>
                <p className="break-all font-mono text-[11px] text-zinc-500">{peer.baseUrl}</p>
                <p className={`text-[11px] ${peer.online ? 'text-emerald-300' : 'text-zinc-500'}`}>{peer.online ? 'Online' : 'Offline'}</p>
              </div>
              <button type="button" className={button} disabled={peerBusy} aria-label={`Unpair ${peer.name}`} onClick={() => onUnpair(peer.id)}>Unpair</button>
            </li>
          ))}
        </ul>
      </section>

      <div className="min-w-0 space-y-4">
        <section className={`${card} space-y-3`}>
          <div>
            <h4 className={`${title} flex items-center gap-2`}><ArrowDownLeft className="h-4 w-4 shrink-0 text-sky-400" /> Show a pairing code</h4>
            <p className="mt-1 text-xs text-zinc-400">Another device connects to this one. Generate a code here and enter it on the other Relay host within five minutes.</p>
          </div>
          {pairCode && (secondsLeft > 0 ? (
            <div className="rounded-xl bg-black/30 p-4 text-center">
              <p className="font-mono text-3xl tracking-[0.25em] text-white">{pairCode.code}</p>
              <p className="mt-1 text-xs text-zinc-500">Expires in {Math.floor(secondsLeft / 60)}:{String(secondsLeft % 60).padStart(2, '0')}</p>
            </div>
          ) : <p className="text-xs text-zinc-400">Pairing code expired.</p>)}
          <button type="button" className={button} disabled={busy} onClick={onGenerateCode}>{pairCode ? 'Generate new 6-digit code' : 'Generate 6-digit code'}</button>
        </section>

        <section className={`${card} space-y-3`}>
          <div>
            <h4 className={`${title} flex items-center gap-2`}><ArrowUpRight className="h-4 w-4 shrink-0 text-sky-400" /> Pair with a device</h4>
            <p className="mt-1 text-xs text-zinc-400">This host connects to another one. Generate a code on the other device, then enter it here.</p>
          </div>
          <p className="text-xs font-medium text-zinc-500">Discovered on Wi-Fi</p>
          {discovered.length > 0 && (
            <div className="space-y-1.5">
              {discovered.map(peer => (
                <button key={peer.id} type="button" aria-pressed={peerUrl === peer.baseUrl} disabled={peerBusy} onClick={() => onPeerUrlChange(peer.baseUrl)} className={`flex w-full min-w-0 items-center gap-2 rounded-xl border px-3 py-2 text-left ${peerUrl === peer.baseUrl ? 'border-sky-400/40 bg-sky-400/10' : 'border-white/[0.08] hover:bg-white/[0.06]'}`}>
                  <span className="h-2 w-2 shrink-0 rounded-full bg-emerald-400" />
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-xs text-zinc-200">{peer.name}</span>
                    <span className="block break-all font-mono text-[11px] text-zinc-500">{peer.baseUrl}</span>
                  </span>
                  <ChevronRight className="h-4 w-4 shrink-0 text-zinc-500" />
                </button>
              ))}
            </div>
          )}
          {!discovered.length && <p className="text-xs text-zinc-500">{peersLoading ? 'Discovering devices…' : 'No devices discovered. Enter a Relay host address manually.'}</p>}
          <form className="space-y-3" onSubmit={event => { event.preventDefault(); if (!peerBusy) onPair(); }}>
            <label className="block space-y-1.5 text-xs text-zinc-400">
              <span>Device address</span>
              <input className={field} type="url" value={peerUrl} placeholder="http://192.168.1.50:8080" required disabled={peerBusy} onChange={event => onPeerUrlChange(event.target.value)} />
            </label>
            <label className="block space-y-1.5 text-xs text-zinc-400">
              <span>Pairing code</span>
              <input className={field} inputMode="numeric" autoComplete="one-time-code" pattern="[0-9]{6}" maxLength={6} value={enteredCode} required placeholder="6-digit code" disabled={peerBusy} onChange={event => onCodeChange(event.target.value.replace(/[^0-9]/g, '').slice(0, 6))} />
            </label>
            <button type="submit" className={primary} disabled={peerBusy || !peerUrl.trim() || enteredCode.length !== 6}>Pair device</button>
          </form>
        </section>
      </div>
    </div>
  );
}
