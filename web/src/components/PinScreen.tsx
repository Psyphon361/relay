import { useEffect, useRef, useState, type FormEvent } from 'react';
import { ArrowRight, Loader2, Lock, ShieldAlert } from 'lucide-react';
import { ApiError, submitPin } from '../lib/api.ts';

interface PinScreenProps {
  nodeName: string;
  onUnlocked: () => void;
}

export function PinScreen({ nodeName, onUnlocked }: PinScreenProps) {
  const [pin, setPin] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [retryRemaining, setRetryRemaining] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    inputRef.current?.focus();
  }, []);

  useEffect(() => {
    if (retryRemaining <= 0) return;
    const timer = window.setInterval(() => {
      setRetryRemaining((prev) => (prev <= 1 ? 0 : prev - 1));
    }, 1000);
    return () => window.clearInterval(timer);
  }, [retryRemaining]);

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    const cleaned = pin.trim();
    if (!cleaned || submitting || retryRemaining > 0) return;

    setSubmitting(true);
    setError(null);
    try {
      const res = await submitPin(cleaned);
      if (res.authenticated) {
        onUnlocked();
      } else {
        setError('Incorrect PIN. Please try again.');
        setPin('');
        inputRef.current?.focus();
      }
    } catch (err) {
      if (err instanceof ApiError) {
        if (err.status === 429 || err.code === 'rate_limited') {
          const wait = err.retryAfterSec && err.retryAfterSec > 0 ? err.retryAfterSec : 60;
          setRetryRemaining(wait);
          setError(`Too many attempts. Try again in ${wait}s.`);
        } else if (err.status === 401 || err.code === 'invalid_pin') {
          setError('Incorrect PIN. Please try again.');
          setPin('');
          inputRef.current?.focus();
        } else {
          setError(err.message || 'Unable to verify PIN.');
        }
      } else {
        setError('Connection failed. Please check the server.');
      }
    } finally {
      setSubmitting(false);
    }
  };

  const isLockedOut = retryRemaining > 0;

  return (
    <main className="relay-canvas flex min-h-screen items-center justify-center px-4 py-12">
      <div className="animate-scale-in w-full max-w-sm">
        <div className="rounded-3xl border border-white/[0.09] bg-[#111114]/90 p-8 shadow-[0_32px_80px_-20px_rgba(0,0,0,0.85),inset_0_1px_0_rgba(255,255,255,0.06)] backdrop-blur-2xl">
          <div className="mb-7 flex flex-col items-center text-center">
            <div className="mb-4 flex h-12 w-12 items-center justify-center rounded-2xl border border-white/[0.12] bg-gradient-to-b from-white/[0.1] to-white/[0.02] shadow-inner">
              <Lock className="h-5 w-5 text-sky-400" strokeWidth={1.8} />
            </div>
            <h1 className="text-xl font-semibold tracking-tight text-white">Relay</h1>
            <p className="mt-1 text-sm text-zinc-400">
              Enter PIN to unlock <span className="text-zinc-200">{nodeName}</span>
            </p>
          </div>

          <form onSubmit={handleSubmit} className="space-y-4">
            <div>
              <label htmlFor="relay-pin" className="sr-only">
                PIN
              </label>
              <input
                ref={inputRef}
                id="relay-pin"
                type="password"
                inputMode="numeric"
                autoComplete="one-time-code"
                placeholder="Enter PIN"
                value={pin}
                disabled={submitting || isLockedOut}
                onChange={(e) => {
                  setPin(e.target.value);
                  if (error && !isLockedOut) setError(null);
                }}
                className="w-full rounded-2xl border border-white/[0.1] bg-[#09090b]/80 px-4 py-3.5 text-center font-mono text-xl tracking-[0.35em] text-white placeholder:font-sans placeholder:text-sm placeholder:tracking-normal placeholder:text-zinc-500 transition-colors focus:border-sky-400/60 focus:ring-2 focus:ring-sky-400/20 focus:outline-none disabled:opacity-50"
              />
            </div>

            {error && (
              <div
                role="alert"
                className="flex items-start gap-2 rounded-xl border border-rose-500/25 bg-rose-500/10 px-3 py-2.5 text-xs text-rose-200"
              >
                <ShieldAlert className="mt-0.5 h-3.5 w-3.5 shrink-0 text-rose-400" />
                <span>
                  {isLockedOut
                    ? `Too many attempts. Please wait ${retryRemaining}s before trying again.`
                    : error}
                </span>
              </div>
            )}

            <button
              type="submit"
              disabled={!pin.trim() || submitting || isLockedOut}
              className="flex w-full items-center justify-center gap-2 rounded-2xl bg-white px-4 py-3 text-sm font-semibold text-zinc-950 transition-all hover:bg-zinc-200 active:scale-[0.99] disabled:cursor-not-allowed disabled:bg-white/20 disabled:text-zinc-400"
            >
              {submitting ? (
                <>
                  <Loader2 className="h-4 w-4 animate-spin" />
                  <span>Unlocking…</span>
                </>
              ) : isLockedOut ? (
                <span>Locked ({retryRemaining}s)</span>
              ) : (
                <>
                  <span>Unlock</span>
                  <ArrowRight className="h-4 w-4" />
                </>
              )}
            </button>
          </form>
        </div>

        <p className="mt-5 text-center text-[11px] text-zinc-600">
          Local network session • protected by PIN
        </p>
      </div>
    </main>
  );
}
