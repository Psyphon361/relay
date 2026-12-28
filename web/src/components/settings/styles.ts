const focusRing = 'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-sky-400/70';

export const card = 'min-w-0 rounded-2xl border border-white/[0.08] bg-white/[0.025] p-4';
export const field = 'min-w-0 w-full rounded-xl border border-white/[0.1] bg-black/30 px-3 py-2.5 text-sm text-zinc-100 placeholder:text-zinc-600 focus:border-sky-400/50 focus:outline-none disabled:opacity-50';
export const button = `inline-flex shrink-0 items-center justify-center gap-2 rounded-xl border border-white/[0.1] bg-white/[0.06] px-3 py-2 text-xs font-medium text-zinc-200 hover:bg-white/[0.12] disabled:opacity-40 disabled:cursor-not-allowed ${focusRing}`;
export const dangerButton = `inline-flex shrink-0 items-center justify-center gap-2 rounded-xl border border-rose-400/20 bg-rose-400/[0.06] px-3 py-2 text-xs font-medium text-rose-300 hover:bg-rose-400/10 disabled:opacity-40 disabled:cursor-not-allowed ${focusRing}`;
export const primary = `inline-flex shrink-0 items-center justify-center gap-2 rounded-xl bg-white px-4 py-2.5 text-xs font-semibold text-zinc-950 hover:bg-zinc-200 disabled:opacity-40 disabled:cursor-not-allowed ${focusRing}`;
export const title = 'text-sm font-semibold text-zinc-100';
