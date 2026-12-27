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
  roots: RootInfo[];
}

export interface MediaItem {
  id: string;
  nodeId: string;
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
}

export interface Season {
  season: number;
  label: string;
  episodes: MediaItem[];
}

export interface Show {
  id: string;
  nodeId: string;
  rootId: string;
  relPath: string;
  title: string;
  episodeCount: number;
  thumbUrl?: string;
  seasons: Season[];
}

export interface PhotoAlbum {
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
