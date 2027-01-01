import type {
  AdminConfig,
  AdminPeersResponse,
  AdminSettings,
  HostFSListing,
  InfoResponse,
  LibraryResponse,
  PairCodeResponse,
  UploadResponse,
  UploadResultFile,
} from '../types.ts';

export class ApiError extends Error {
  status: number;
  code?: string;
  retryAfterSec?: number;

  constructor(status: number, message: string, code?: string, retryAfterSec?: number) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
    this.retryAfterSec = retryAfterSec;
  }
}

async function parseError(res: Response): Promise<ApiError> {
  let code: string | undefined;
  let retryAfterSec: number | undefined;
  try {
    const data = (await res.json()) as { error?: string; retryAfterSec?: number };
    code = data.error;
    retryAfterSec = data.retryAfterSec;
  } catch {
    // Non-JSON error body
  }
  const message = code || `Request failed (${res.status})`;
  return new ApiError(res.status, message, code, retryAfterSec);
}

export async function fetchInfo(): Promise<InfoResponse> {
  const res = await fetch('/api/v1/info', { credentials: 'same-origin' });
  if (!res.ok) throw await parseError(res);
  return (await res.json()) as InfoResponse;
}

export async function submitPin(pin: string): Promise<{ authenticated: boolean }> {
  const res = await fetch('/api/v1/auth', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ pin }),
  });
  if (!res.ok) throw await parseError(res);
  return (await res.json()) as { authenticated: boolean };
}

export async function logout(): Promise<void> {
  await fetch('/api/v1/auth/logout', {
    method: 'POST',
    credentials: 'same-origin',
  });
}

export async function fetchLibrary(): Promise<LibraryResponse> {
  const res = await fetch('/api/v1/library', { credentials: 'same-origin' });
  if (!res.ok) throw await parseError(res);
  return (await res.json()) as LibraryResponse;
}

export async function refreshLibrary(): Promise<{ ok: boolean; scannedAt: string }> {
  const res = await fetch('/api/v1/library/refresh', {
    method: 'POST',
    credentials: 'same-origin',
  });
  if (!res.ok) throw await parseError(res);
  return (await res.json()) as { ok: boolean; scannedAt: string };
}

/**
 * Asks whether a media link still has a file behind it. Only a 404 means the file
 * is gone: offline devices, expired links and server errors are 'unreachable'.
 */
export async function checkMedia(url: string): Promise<'ok' | 'gone' | 'unreachable'> {
  const abort = new AbortController();
  const timer = window.setTimeout(() => abort.abort(), 8000);
  try {
    // A bare HEAD needs no CORS preflight on paired-device links.
    const res = await fetch(url, { method: 'HEAD', cache: 'no-store', signal: abort.signal });
    if (res.status === 404) return 'gone';
    return res.ok ? 'ok' : 'unreachable';
  } catch {
    return 'unreachable';
  } finally {
    window.clearTimeout(timer);
  }
}

async function adminRequest<T>(path: string, method = 'GET', body?: object): Promise<T> {
  const res = await fetch(`/api/v1/admin/${path}`, {
    method,
    credentials: 'same-origin',
    ...(body && {
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    }),
  });
  if (!res.ok) throw await parseError(res);
  return (await res.json()) as T;
}

export function fetchAdminConfig(): Promise<AdminConfig> {
  return adminRequest('config');
}

export function addAdminRoot(path: string, name?: string): Promise<AdminConfig> {
  return adminRequest('roots', 'POST', { path, name });
}

export function removeAdminRoot(id: string): Promise<AdminConfig> {
  return adminRequest(`roots/${encodeURIComponent(id)}`, 'DELETE');
}

export function updateAdminSettings(settings: AdminSettings): Promise<AdminConfig> {
  return adminRequest('settings', 'POST', settings);
}

export function shutdownServer(): Promise<{ ok: boolean }> {
  return adminRequest('shutdown', 'POST');
}

export function fetchHostFS(path?: string): Promise<HostFSListing> {
  return adminRequest(path === undefined ? 'fs' : `fs?path=${encodeURIComponent(path)}`);
}

export function fetchAdminPeers(): Promise<AdminPeersResponse> {
  return adminRequest('peers');
}

export function generatePairCode(): Promise<PairCodeResponse> {
  return adminRequest('peers/pair-code', 'POST');
}

export function pairPeer(baseUrl: string, code: string): Promise<AdminPeersResponse> {
  return adminRequest('peers/pair', 'POST', { baseUrl, code });
}

export function changePeerAddress(id: string, baseUrl: string): Promise<AdminPeersResponse> {
  return adminRequest('peers/address', 'POST', { id, baseUrl });
}

export function unpairPeer(id: string): Promise<AdminPeersResponse> {
  return adminRequest(`peers/${encodeURIComponent(id)}`, 'DELETE');
}

/** Asks which of these files the host already has; '' for those it does not. */
export async function checkUploads(subdir: string, files: { name: string; size: number; modified: number }[]): Promise<string[]> {
  const res = await fetch('/api/v1/upload/check', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ subdir, files: files.map(({ name, size, modified }) => ({ name, size, modified })) }),
    // Long enough for a disk that has to wake up first.
    signal: AbortSignal.timeout(30_000),
  });
  if (!res.ok) throw await parseError(res);
  return ((await res.json()) as { saved: string[] }).saved;
}

/** Why the host refused an upload whose connection broke; '' if it did not. */
export async function uploadRefusal(attempt: string): Promise<string> {
  const res = await fetch(`/api/v1/upload/result?attempt=${encodeURIComponent(attempt)}`, { credentials: 'same-origin' });
  if (!res.ok) throw await parseError(res);
  return ((await res.json()) as { error: string }).error;
}

/** Whether the host answers at all, within a few seconds. */
export async function hostReachable(): Promise<boolean> {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), 4000);
  try {
    return (await fetch('/api/v1/info', { cache: 'no-store', signal: controller.signal })).ok;
  } catch {
    return false;
  } finally {
    clearTimeout(timer);
  }
}

export function uploadFile(
  file: Blob,
  { name, modified, subdir }: { name: string; modified: number; subdir: string },
  attempt: string,
  onProgress: (loaded: number) => void,
  onSent: () => void,
): { promise: Promise<UploadResultFile>; abort: () => void } {
  const xhr = new XMLHttpRequest();
  const formData = new FormData();
  if (subdir) formData.append('subdir', subdir);
  formData.append('file', file, name);

  const promise = new Promise<UploadResultFile>((resolve, reject) => {
    xhr.open('POST', `/api/v1/upload?modified=${modified}&attempt=${encodeURIComponent(attempt)}`, true);
    xhr.withCredentials = true;
    xhr.upload.onprogress = (event) => onProgress(event.loaded);
    // The host still has to finish writing the file.
    xhr.upload.onload = onSent;
    xhr.onload = () => {
      let body: Partial<UploadResponse> & { error?: string } = {};
      try {
        body = JSON.parse(xhr.responseText) as typeof body;
      } catch {
        // Reported below.
      }
      const saved = body.uploaded?.[0];
      if (xhr.status >= 200 && xhr.status < 300 && saved) resolve(saved);
      else reject(new ApiError(xhr.status, body.error ?? `Upload failed (${xhr.status})`, body.error));
    };
    xhr.onerror = () => reject(new ApiError(0, 'Network error during upload', 'network_error'));
    xhr.onabort = () => reject(new ApiError(0, 'Upload stopped', 'aborted'));
    xhr.send(formData);
  });
  return { promise, abort: () => xhr.abort() };
}
