import { useEffect, useMemo, useState } from 'react';
import { QRCodeSVG } from 'qrcode.react';
import { Check, Copy, Globe, Lock, ShieldCheck, X } from 'lucide-react';
import { copyText } from '../lib/utils.ts';
import type { InfoResponse } from '../types.ts';

interface ShareModalProps {
  info: InfoResponse;
  onClose: () => void;
}

export function ShareModal({ info, onClose }: ShareModalProps) {
  const allUrls = useMemo(() => {
    const items: Array<{ label: string; url: string }> = [];
    for (const url of info.urls) {
      items.push({ label: 'LAN', url });
    }
    if (info.mdnsUrl && !info.urls.includes(info.mdnsUrl)) {
      items.push({ label: 'mDNS', url: info.mdnsUrl });
    }
    if (items.length === 0) {
      items.push({ label: 'Local', url: window.location.origin });
    }
    return items;
  }, [info.urls, info.mdnsUrl]);

  const [selectedUrl, setSelectedUrl] = useState(allUrls[0].url);
  const [copiedUrl, setCopiedUrl] = useState<string | null>(null);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose]);

  const handleCopy = async (url: string) => {
    const ok = await copyText(url);
    if (ok) {
      setCopiedUrl(url);
      window.setTimeout(() => setCopiedUrl((prev) => (prev === url ? null : prev)), 2000);
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center p-4"
      role="dialog"
      aria-modal="true"
      aria-label="Share Relay"
    >
      <div
        onClick={onClose}
        className="animate-fade-in absolute inset-0 bg-black/75 backdrop-blur-md"
      />

      <div className="animate-scale-in relative w-full max-w-md overflow-hidden rounded-3xl border border-white/[0.1] bg-[#111114] shadow-[0_32px_80px_-20px_rgba(0,0,0,0.9)]">
        {/* Header */}
        <div className="flex items-center justify-between border-b border-white/[0.07] px-5 py-4">
          <div>
            <h2 className="text-[15px] font-semibold text-white">Share Relay</h2>
            <p className="text-xs text-zinc-500">
              Scan on phone or tablet on the same Wi-Fi
            </p>
          </div>
          <button
            type="button"
            onClick={onClose}
            aria-label="Close"
            className="flex h-8 w-8 items-center justify-center rounded-full border border-white/[0.08] bg-white/[0.04] text-zinc-400 hover:bg-white/[0.1] hover:text-white"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        {/* Body */}
        <div className="space-y-5 p-5">
          {/* QR Card */}
          <div className="flex flex-col items-center">
            <div className="rounded-2xl bg-white p-4 shadow-[0_12px_40px_-10px_rgba(0,0,0,0.8)]">
              <QRCodeSVG
                value={selectedUrl}
                size={184}
                level="M"
                bgColor="#ffffff"
                fgColor="#09090b"
              />
            </div>
            <p className="mt-3 font-mono text-xs text-zinc-300">{selectedUrl}</p>
          </div>

          {/* Security / Mode Badges */}
          <div className="flex flex-wrap items-center justify-center gap-2">
            <span
              className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-[11px] font-medium ${
                info.authRequired
                  ? 'border-sky-400/25 bg-sky-400/10 text-sky-300'
                  : 'border-white/[0.08] bg-white/[0.04] text-zinc-400'
              }`}
            >
              <Lock className="h-3 w-3" />
              <span>{info.authRequired ? 'PIN Protected' : 'Open on LAN'}</span>
            </span>

            <span
              className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-[11px] font-medium ${
                info.readOnly
                  ? 'border-amber-400/25 bg-amber-400/10 text-amber-300'
                  : 'border-emerald-400/20 bg-emerald-400/10 text-emerald-300'
              }`}
            >
              <ShieldCheck className="h-3 w-3" />
              <span>{info.readOnly ? 'Read-Only Mode' : 'Read & Upload'}</span>
            </span>
          </div>

          {/* URL list */}
          <div className="space-y-2">
            <p className="text-[11px] font-medium tracking-wider text-zinc-500 uppercase">
              Available addresses
            </p>
            <div className="space-y-1.5">
              {allUrls.map(({ label, url }) => {
                const isSelected = selectedUrl === url;
                const isCopied = copiedUrl === url;
                return (
                  <div
                    key={`${label}-${url}`}
                    className={`flex items-center justify-between gap-2 rounded-xl border px-3 py-2 transition-colors ${
                      isSelected
                        ? 'border-sky-400/35 bg-sky-400/[0.07]'
                        : 'border-white/[0.07] bg-white/[0.02] hover:border-white/[0.14]'
                    }`}
                  >
                    <button
                      type="button"
                      onClick={() => setSelectedUrl(url)}
                      className="flex min-w-0 flex-1 items-center gap-2 text-left focus:outline-none"
                    >
                      <Globe className="h-3.5 w-3.5 shrink-0 text-zinc-500" />
                      <span className="shrink-0 rounded bg-white/[0.07] px-1.5 py-0.5 font-mono text-[9px] font-medium text-zinc-300 uppercase">
                        {label}
                      </span>
                      <span className="truncate font-mono text-xs text-zinc-200">
                        {url}
                      </span>
                    </button>

                    <button
                      type="button"
                      onClick={() => handleCopy(url)}
                      aria-label={`Copy ${url}`}
                      className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg border border-white/[0.08] bg-white/[0.04] text-zinc-300 transition-colors hover:bg-white/[0.12] hover:text-white"
                    >
                      {isCopied ? (
                        <Check className="h-3.5 w-3.5 text-emerald-400" />
                      ) : (
                        <Copy className="h-3.5 w-3.5" />
                      )}
                    </button>
                  </div>
                );
              })}
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
