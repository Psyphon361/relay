import type {
  AdminConfig,
  AdminPeersResponse,
  AdminSettings,
  HostFSListing,
  InfoResponse,
  LibraryResponse,
  PairCodeResponse,
  UploadResponse,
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

export interface UploadProgressInfo {
  loaded: number;
  total: number;
  percent: number;
  bytesPerSec: number;
}

export interface UploadHandle {
  promise: Promise<UploadResponse>;
  abort: () => void;
}

export function uploadFiles(
  files: File[],
  subdir: string,
  onProgress: (info: UploadProgressInfo) => void,
): UploadHandle {
  const xhr = new XMLHttpRequest();
  const formData = new FormData();
  const trimmedSubdir = subdir.trim();
  if (trimmedSubdir) {
    formData.append('subdir', trimmedSubdir);
  }
  for (const file of files) {
    formData.append('file', file, file.name);
  }

  let lastTime = Date.now();
  let lastLoaded = 0;
  let smoothedSpeed = 0;

  const promise = new Promise<UploadResponse>((resolve, reject) => {
    xhr.open('POST', '/api/v1/upload', true);
    xhr.withCredentials = true;

    xhr.upload.onprogress = (event) => {
      if (!event.lengthComputable) return;
      const now = Date.now();
      const elapsedSec = (now - lastTime) / 1000;
      if (elapsedSec >= 0.15 || event.loaded === event.total) {
        const delta = event.loaded - lastLoaded;
        const instantSpeed = elapsedSec > 0 ? delta / elapsedSec : 0;
        smoothedSpeed = smoothedSpeed === 0 ? instantSpeed : smoothedSpeed * 0.65 + instantSpeed * 0.35;
        lastTime = now;
        lastLoaded = event.loaded;
      }
      onProgress({
        loaded: event.loaded,
        total: event.total,
        percent: event.total > 0 ? Math.min(100, (event.loaded / event.total) * 100) : 0,
        bytesPerSec: smoothedSpeed,
      });
    };

    xhr.onload = () => {
      if (xhr.status >= 200 && xhr.status < 300) {
        try {
          resolve(JSON.parse(xhr.responseText) as UploadResponse);
        } catch {
          reject(new ApiError(xhr.status, 'Invalid server response'));
        }
        return;
      }
      let code: string | undefined;
      try {
        const parsed = JSON.parse(xhr.responseText) as { error?: string };
        code = parsed.error;
      } catch {
        // Ignore parse error
      }
      reject(new ApiError(xhr.status, code || `Upload failed (${xhr.status})`, code));
    };

    xhr.onerror = () => {
      reject(new ApiError(0, 'Network error during upload', 'network_error'));
    };

    xhr.onabort = () => {
      reject(new ApiError(0, 'Upload cancelled', 'aborted'));
    };

    xhr.send(formData);
  });

  return {
    promise,
    abort: () => xhr.abort(),
  };
}
