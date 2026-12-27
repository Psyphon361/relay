import type { PlaybackProgress } from '../types.ts';

const STORAGE_KEY = 'relay:playback_progress:v1';
const MAX_ENTRIES = 200;

export function getAllProgress(): Record<string, PlaybackProgress> {
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as unknown;
    if (!parsed || typeof parsed !== 'object') return {};
    return parsed as Record<string, PlaybackProgress>;
  } catch {
    return {};
  }
}

function writeAllProgress(map: Record<string, PlaybackProgress>): void {
  try {
    const entries = Object.values(map);
    if (entries.length > MAX_ENTRIES) {
      entries.sort((a, b) => b.updatedAt - a.updatedAt);
      const trimmed: Record<string, PlaybackProgress> = {};
      for (const entry of entries.slice(0, MAX_ENTRIES)) {
        trimmed[entry.itemId] = entry;
      }
      window.localStorage.setItem(STORAGE_KEY, JSON.stringify(trimmed));
      return;
    }
    window.localStorage.setItem(STORAGE_KEY, JSON.stringify(map));
  } catch {
    // Ignore storage quota or privacy-mode errors
  }
}

export function getProgress(itemId: string): PlaybackProgress | null {
  const map = getAllProgress();
  return map[itemId] ?? null;
}

export function saveProgress(itemId: string, currentTime: number, duration: number): void {
  if (!itemId || !Number.isFinite(currentTime) || !Number.isFinite(duration) || duration <= 0) {
    return;
  }

  // Clear progress when near the end (>= 92% or <= 15s remaining on videos > 60s)
  const ratio = currentTime / duration;
  const remaining = duration - currentTime;
  if (ratio >= 0.92 || (duration > 60 && remaining <= 15)) {
    clearProgress(itemId);
    return;
  }

  // Don't clutter continue-watching with tiny accidental starts
  if (currentTime < 5) {
    return;
  }

  const map = getAllProgress();
  map[itemId] = {
    itemId,
    currentTime,
    duration,
    updatedAt: Date.now(),
  };
  writeAllProgress(map);
}

export function clearProgress(itemId: string): void {
  const map = getAllProgress();
  if (!(itemId in map)) return;
  delete map[itemId];
  writeAllProgress(map);
}

export function getProgressPercent(progress: PlaybackProgress | null | undefined): number {
  if (!progress || progress.duration <= 0) return 0;
  return Math.max(0, Math.min(100, (progress.currentTime / progress.duration) * 100));
}
