# Known functional issues (next round)

- Library load blocks about 2.5 s while a paired device is offline (the server waits for the peer timeout on every request).
- Incomplete downloads (`.mkv.part`) and `.nfo`/`.txt` files are listed under Other files.
- `.heic`, `.heif` and `.avif` photos have no thumbnails.
- `vlc://` links may not open on a stock macOS VLC install.
- Drop subfolders must already exist; the server rejects new ones.
- With several shared folders, Drop cannot name the upload folder (`/api/v1/info` does not include `uploadRootId`).
- Windows thumbnails are only compile-checked; ffmpeg must be installed on that PC.
- Settings lists only devices you can see, not devices that can see you, so that access cannot be removed there.
