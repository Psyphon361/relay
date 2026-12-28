// Host paths may be POSIX ("/Users/me") or Windows ("C:\Users\me", "\\server\share").

export interface Crumb {
  label: string;
  path: string;
}

export function isWindowsPath(path: string) {
  return /^[A-Za-z]:|^\\\\/.test(path);
}

/** Comparison key: ignores trailing separators, and case and slash style on Windows. */
export function pathKey(path: string) {
  if (isWindowsPath(path)) return path.replace(/\//g, '\\').replace(/\\+$/, '').toLowerCase();
  return path.replace(/\/+$/, '') || '/';
}

/** Each segment of an absolute host path with the cumulative path leading to it. */
export function breadcrumbs(current: string): Crumb[] {
  if (!current) return [];
  if (!isWindowsPath(current)) {
    const parts = current.split('/').filter(Boolean);
    return [
      { label: '/', path: '/' },
      ...parts.map((label, index) => ({ label, path: `/${parts.slice(0, index + 1).join('/')}` })),
    ];
  }
  const unc = current.startsWith('\\\\');
  const parts = current.split(/[\\/]+/).filter(Boolean);
  // A UNC root is "\\server\share"; a drive root needs its trailing backslash ("C:\").
  const rootLength = unc ? Math.min(2, parts.length) : 1;
  const root = unc ? `\\\\${parts.slice(0, rootLength).join('\\')}` : `${parts[0]}\\`;
  const rest = parts.slice(rootLength);
  return [
    { label: unc ? root : parts[0], path: root },
    ...rest.map((label, index) => ({ label, path: `${root.replace(/\\$/, '')}\\${rest.slice(0, index + 1).join('\\')}` })),
  ];
}
