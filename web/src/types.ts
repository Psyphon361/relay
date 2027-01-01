export type TabId = 'movies' | 'shows' | 'photos' | 'drop';

export interface RootInfo {
  id: string;
  name: string;
}

export interface InfoResponse {
  apiVersion: string;
  nodeId: string;
  nodeName: string;
  hostname: string;
  port: number;
  urls: string[];
  mdnsUrl: string;
  authRequired: boolean;
  authenticated: boolean;
  readOnly: boolean;
  uploadEnabled: boolean;
  /** Omitted when uploads are disabled. */
  uploadRootId?: string;
  /** How many small files to send at once. */
  uploadParallel?: number;
  roots: RootInfo[];
  isLocalHost?: boolean;
  /** Set when Settings is on another port, which only this computer can reach. */
  settingsPort?: number;
}

export interface SubtitleTrack {
  id: string;
  label: string;
  lang?: string;
  relPath: string;
  url: string;
}

export interface NodeSummary {
  id: string;
  name: string;
  local: boolean;
  online: boolean;
  baseUrl?: string;
}

export interface MediaItem {
  id: string;
  nodeId: string;
  nodeName?: string;
  rootId: string;
  relPath: string;
  name: string;
  title: string;
  kind: 'video' | 'photo' | 'other' | string;
  ext: string;
  mime: string;
  size: number;
  modTime: string;
  streamUrl: string;
  downloadUrl: string;
  thumbUrl?: string;
  externalStreamUrl?: string;
  album?: string;
  season?: number;
  episode?: number;
  subtitles?: SubtitleTrack[];
}

export interface Season {
  season: number;
  label: string;
  episodes: MediaItem[];
}

export interface Show {
  id: string;
  nodeId: string;
  nodeName?: string;
  rootId: string;
  relPath: string;
  title: string;
  episodeCount: number;
  thumbUrl?: string;
  seasons: Season[];
}

export interface PhotoAlbum {
  nodeId?: string;
  nodeName?: string;
  rootId: string;
  relPath: string;
  title: string;
  count: number;
  coverThumbUrl?: string;
  zipUrl: string;
}

export interface LibraryResponse {
  nodeId: string;
  nodeName: string;
  scannedAt: string;
  movies: MediaItem[];
  shows: Show[];
  photos: MediaItem[];
  photoAlbums: PhotoAlbum[];
  other: MediaItem[];
  nodes?: NodeSummary[];
}

export type LibrarySnapshot = LibraryResponse;

export interface AdminRoot extends RootInfo {
  path: string;
}

export interface DiscoveredPeer {
  id: string;
  name: string;
  baseUrl: string;
}

export interface PeerSummary extends DiscoveredPeer {
  online: boolean;
  seesTheirFiles: boolean;
  canSeeYourFiles: boolean;
  problem?: 'outdated' | 'pair_again';
}

export interface AdminConfig {
  nodeId: string;
  nodeName: string;
  hostname: string;
  port: number;
  readOnly: boolean;
  hasPin: boolean;
  uploadRootId: string;
  uploadParallel: number;
  roots: AdminRoot[];
  peers: PeerSummary[];
}

export interface AdminSettings {
  nodeName?: string;
  readOnly?: boolean;
  uploadRootId?: string;
  uploadParallel?: number;
  pin?: string;
  clearPin?: boolean;
}

export interface HostDirEntry {
  name: string;
  path: string;
  hasChildren: boolean;
}

export interface HostFSListing {
  current: string;
  parent: string;
  shortcuts: HostDirEntry[];
  dirs: HostDirEntry[];
}

export interface AdminPeersResponse {
  paired: PeerSummary[];
  discovered: DiscoveredPeer[];
}

export interface PairCodeResponse {
  code: string;
  expiresAt: string;
}

export interface UploadResultFile {
  name: string;
  relPath: string;
  size: number;
}

export interface UploadResponse {
  uploaded: UploadResultFile[];
}

export interface PlaybackProgress {
  itemId: string;
  currentTime: number;
  duration: number;
  updatedAt: number;
}
