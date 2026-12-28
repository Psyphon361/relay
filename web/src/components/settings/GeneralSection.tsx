import { card, button, dangerButton, field, title } from './styles.ts';

interface GeneralFormProps {
  id: string;
  busy: boolean;
  hasPin: boolean;
  nodeName: string;
  readOnly: boolean;
  pin: string;
  clearPin: boolean;
  onNodeNameChange: (value: string) => void;
  onReadOnlyChange: (value: boolean) => void;
  onPinChange: (value: string) => void;
  onClearPinChange: (value: boolean) => void;
  onSubmit: () => void;
}

/** The Save button lives outside this form and targets it through `id`. */
export function GeneralForm({ id, busy, hasPin, nodeName, readOnly, pin, clearPin, onNodeNameChange, onReadOnlyChange, onPinChange, onClearPinChange, onSubmit }: GeneralFormProps) {
  return (
    <form id={id} className="grid grid-cols-1 gap-4 lg:grid-cols-2" onSubmit={event => { event.preventDefault(); onSubmit(); }}>
      <section className={`${card} space-y-4`}>
        <h4 className={title}>Host</h4>
        <label className="block space-y-1.5 text-xs text-zinc-400">
          <span>Host name</span>
          <input className={field} value={nodeName} disabled={busy} onChange={event => onNodeNameChange(event.target.value)} required />
        </label>
        <div className="flex items-center justify-between gap-3">
          <div className="min-w-0">
            <p className="text-sm text-zinc-200">Read-only mode</p>
            <p className="text-xs text-zinc-500">Disable uploads to this host.</p>
          </div>
          <button type="button" role="switch" aria-checked={readOnly} aria-label="Read-only mode" disabled={busy} onClick={() => onReadOnlyChange(!readOnly)} className={`relative h-6 w-11 shrink-0 rounded-full transition-colors disabled:opacity-50 ${readOnly ? 'bg-sky-500' : 'bg-zinc-700'}`}>
            <span className={`absolute left-0.5 top-0.5 h-5 w-5 rounded-full bg-white shadow transition-transform ${readOnly ? 'translate-x-5' : ''}`} />
          </button>
        </div>
      </section>
      <section className={`${card} space-y-3`}>
        <div className="flex items-center justify-between gap-2">
          <h4 className={title}>Access PIN</h4>
          <span className={`rounded-full px-2 py-0.5 text-[10px] font-medium ${hasPin ? 'bg-emerald-400/10 text-emerald-300' : 'bg-white/[0.06] text-zinc-400'}`}>{hasPin ? 'Enabled' : 'Disabled'}</span>
        </div>
        <p className="text-xs text-zinc-400">{hasPin ? 'PIN protection is enabled.' : 'PIN protection is disabled.'}</p>
        <label className="block space-y-1.5 text-xs text-zinc-400">
          <span>{hasPin ? 'Change PIN' : 'Set PIN'}</span>
          <input className={field} type="password" inputMode="numeric" autoComplete="new-password" pattern="[0-9]{4,}" placeholder="At least four digits" value={pin} disabled={busy || clearPin} onChange={event => onPinChange(event.target.value)} />
        </label>
        {hasPin && <label className="flex items-center gap-2 text-sm text-zinc-300"><input type="checkbox" checked={clearPin} disabled={busy} onChange={event => onClearPinChange(event.target.checked)} /> Clear PIN protection</label>}
        <p className="text-xs text-zinc-500">Changing or clearing the PIN signs out existing sessions.</p>
      </section>
    </form>
  );
}

interface ServerCardProps {
  busy: boolean;
  stopped: boolean;
  confirming: boolean;
  error: string;
  onRequestStop: () => void;
  onCancel: () => void;
  onConfirm: () => void;
}

export function ServerCard({ busy, stopped, confirming, error, onRequestStop, onCancel, onConfirm }: ServerCardProps) {
  return (
    <section className="space-y-3 rounded-2xl border border-rose-400/15 bg-white/[0.025] p-4">
      {stopped ? (
        <p role="status" className="text-sm text-zinc-300">Relay server stopped. You can close this tab.</p>
      ) : (
        <>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="min-w-0 flex-1">
              <h4 className={title}>Relay server</h4>
              <p id="shutdown-description" className="text-xs text-zinc-500">{confirming ? 'Stop sharing and disconnect all devices?' : 'Stop Relay on this host.'}</p>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              {confirming && <button type="button" className={button} disabled={busy} onClick={onCancel}>Cancel</button>}
              <button type="button" aria-describedby="shutdown-description" disabled={busy} className={dangerButton} onClick={confirming ? onConfirm : onRequestStop}>{confirming ? 'Confirm Stop' : 'Stop Relay Server'}</button>
            </div>
          </div>
          {error && <p role="alert" className="break-words text-xs text-rose-300">Could not stop Relay. {error}</p>}
        </>
      )}
    </section>
  );
}
