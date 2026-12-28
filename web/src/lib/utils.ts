import type { InfoResponse } from '../types.ts';

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  const idx = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  const value = bytes / Math.pow(1024, idx);
  return `${value >= 100 || idx === 0 ? value.toFixed(0) : value.toFixed(1)} ${units[idx]}`;
}

export function formatDuration(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return '0:00';
  const total = Math.floor(seconds);
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = total % 60;
  if (h > 0) {
    return `${h}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`;
  }
  return `${m}:${String(s).padStart(2, '0')}`;
}

export function formatSpeed(bytesPerSec: number): string {
  if (!Number.isFinite(bytesPerSec) || bytesPerSec <= 0) return '0 MB/s';
  const mb = bytesPerSec / (1024 * 1024);
  if (mb < 0.1) {
    return `${(bytesPerSec / 1024).toFixed(0)} KB/s`;
  }
  return `${mb.toFixed(mb >= 10 ? 1 : 2)} MB/s`;
}

export function formatRelativeTime(iso: string): string {
  const time = Date.parse(iso);
  if (Number.isNaN(time)) return '';
  const diffSec = Math.max(0, Math.round((Date.now() - time) / 1000));
  if (diffSec < 10) return 'just now';
  if (diffSec < 60) return `${diffSec}s ago`;
  const diffMin = Math.round(diffSec / 60);
  if (diffMin < 60) return `${diffMin}m ago`;
  const diffHr = Math.round(diffMin / 60);
  if (diffHr < 24) return `${diffHr}h ago`;
  const diffDay = Math.round(diffHr / 24);
  return `${diffDay}d ago`;
}

const platform = typeof navigator === 'undefined' ? '' : navigator.platform;

/** macOS only: iPadOS also reports "MacIntel", but has touch points. */
export const isMacOS = platform.startsWith('Mac') && navigator.maxTouchPoints <= 1;

const userAgent = typeof navigator === 'undefined' ? '' : navigator.userAgent;

export const isIOS =
  /iPad|iPhone|iPod/.test(userAgent) || (platform.startsWith('Mac') && navigator.maxTouchPoints > 1);

export const isAndroid = /Android/.test(userAgent);

export const searchShortcut = /^(Mac|iPhone|iPad)/.test(platform) ? '⌘K' : 'Ctrl K';

/** External players worth naming on this platform. */
export const externalPlayers = isMacOS ? 'VLC or IINA' : 'VLC';

export function getAbsoluteUrl(pathOrUrl: string): string {
  try {
    return new URL(pathOrUrl, window.location.origin).toString();
  } catch {
    return pathOrUrl;
  }
}

/** Mobile only: desktop VLC on macOS and Windows registers no URL scheme. */
export function buildVlcUrl(absoluteUrl: string): string {
  return isIOS
    ? `vlc-x-callback://x-callback-url/stream?url=${encodeURIComponent(absoluteUrl)}`
    : `vlc://${absoluteUrl}`;
}

/** Saves a one-entry .m3u playlist for a desktop player to open. */
export function downloadPlaylist(title: string, absoluteUrl: string): void {
  const line = (value: string) => value.replace(/[\r\n]+/g, ' ').trim();
  const content = `#EXTM3U\n#EXTINF:-1,${line(title)}\n${line(absoluteUrl)}\n`;
  const href = URL.createObjectURL(new Blob([content], { type: 'audio/x-mpegurl' }));
  const link = document.createElement('a');
  link.href = href;
  link.download = `${line(title).replace(/[/\\:<>"|?*]/g, '_') || 'video'}.m3u`;
  document.body.appendChild(link);
  link.click();
  link.remove();
  window.setTimeout(() => URL.revokeObjectURL(href), 10000);
}

export function buildIinaUrl(absoluteUrl: string): string {
  return `iina://weblink?url=${encodeURIComponent(absoluteUrl)}`;
}

/** Addresses other devices can use to reach this host. */
export function getShareUrls(info: Pick<InfoResponse, 'urls' | 'mdnsUrl'>): Array<{ label: string; url: string }> {
  const items = info.urls.map((url) => ({ label: 'LAN', url }));
  if (info.mdnsUrl && !info.urls.includes(info.mdnsUrl)) {
    items.push({ label: 'mDNS', url: info.mdnsUrl });
  }
  if (items.length === 0) {
    items.push({ label: 'Local', url: window.location.origin });
  }
  return items;
}

/**
 * Copies text to clipboard, falling back to a hidden textarea + execCommand('copy')
 * when navigator.clipboard is unavailable (e.g. plain http://192.168.x.x).
 */
export async function copyText(text: string): Promise<boolean> {
  if (typeof navigator !== 'undefined' && navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      // Fall through to execCommand fallback
    }
  }

  try {
    const textarea = document.createElement('textarea');
    textarea.value = text;
    textarea.setAttribute('readonly', '');
    textarea.style.position = 'fixed';
    textarea.style.top = '-9999px';
    textarea.style.left = '-9999px';
    textarea.style.opacity = '0';
    document.body.appendChild(textarea);
    textarea.focus();
    textarea.select();
    textarea.setSelectionRange(0, text.length);
    const ok = document.execCommand('copy');
    document.body.removeChild(textarea);
    return ok;
  } catch {
    return false;
  }
}

export function normalizeExt(ext: string): string {
  return (ext || '').replace(/^\./, '').toUpperCase() || 'FILE';
}

export function formatEpisodeCode(season?: number, episode?: number): string | null {
  if (season == null && episode == null) return null;
  if (season != null && episode != null) {
    return `S${String(season).padStart(2, '0')}E${String(episode).padStart(2, '0')}`;
  }
  if (episode != null) {
    return `E${String(episode).padStart(2, '0')}`;
  }
  return `S${String(season).padStart(2, '0')}`;
}

export interface CodecWarning {
  severity: 'warn' | 'info';
  message: string;
}

/**
 * Runtime codec / container check via HTMLVideoElement.canPlayType
 * plus filename heuristics for MKV/HEVC/AVI/etc.
 */
export function getCodecWarning(ext: string, mime: string, name: string): CodecWarning | null {
  if (typeof document === 'undefined') return null;
  const video = document.createElement('video');
  const lowerExt = (ext || '').toLowerCase();
  const lowerName = (name || '').toLowerCase();

  const isMkv = lowerExt === '.mkv' || lowerName.endsWith('.mkv');
  const isHevcName = /\b(x265|h\.?265|hevc|10bit|hdr)\b/i.test(lowerName);
  const isLegacy = ['.avi', '.wmv', '.flv', '.ts', '.m2ts', '.vob'].includes(lowerExt);

  const canPlayHevc =
    video.canPlayType('video/mp4; codecs="hvc1.1.6.L93.B0"') !== '' ||
    video.canPlayType('video/mp4; codecs="hev1.1.6.L93.B0"') !== '';

  if (isMkv) {
    const canPlayMkv =
      video.canPlayType('video/x-matroska') !== '' ||
      video.canPlayType('video/webm; codecs="vp8, vorbis"') !== '';
    return {
      severity: 'warn',
      message: canPlayMkv
        ? `MKV: audio or subtitles may be missing here. Try ${externalPlayers}.`
        : `MKV may not play in this browser. Try ${externalPlayers}.`,
    };
  }

  if (isLegacy) {
    return {
      severity: 'warn',
      message: `${normalizeExt(lowerExt)} rarely plays in browsers. Try ${externalPlayers}.`,
    };
  }

  if (isHevcName && !canPlayHevc) {
    return {
      severity: 'warn',
      message: `HEVC video may not decode here. Try ${externalPlayers}.`,
    };
  }

  if (mime) {
    const support = video.canPlayType(mime);
    if (support === '') {
      return {
        severity: 'warn',
        message: `No native support for ${mime}. Try ${externalPlayers} if it fails.`,
      };
    }
  }

  if (isHevcName) {
    return {
      severity: 'info',
      message: `HEVC: if audio or subtitles are missing, try ${externalPlayers}.`,
    };
  }

  return null;
}

/**
 * Simple fuzzy-ish match: checks substring first, then ordered token match.
 */
export function matchesQuery(query: string, ...fields: Array<string | undefined>): boolean {
  const q = query.trim().toLowerCase();
  if (!q) return true;
  const tokens = q.split(/\s+/).filter(Boolean);
  const haystack = fields.filter(Boolean).join(' ').toLowerCase();
  return tokens.every((token) => haystack.includes(token));
}
