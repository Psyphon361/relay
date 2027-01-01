# Relay

An ultra-slim, single-binary media server for your home Wi-Fi. Stream movies and TV shows, browse a photo gallery, and send files back to your computer with Drop. The browser interface is embedded in the executable.

## Screenshots

![Library view](docs/screenshots/library.jpg)

The library shown here is made-up demo content.

*Library: browse shared movies as a grid, a list or folders.*

<p>
  <img src="docs/screenshots/shows.jpg" alt="TV shows view" width="48%">
  <img src="docs/screenshots/settings.jpg" alt="Settings view" width="48%">
</p>

*Shows (left) and Settings (right).*

<p>
  <img src="docs/screenshots/folders.jpg" alt="Photos in the Folders layout" width="48%">
  <img src="docs/screenshots/drop.jpg" alt="Drop view with uploads in progress" width="48%">
</p>

*Photos arranged by folder (left) and uploads in Drop (right).*

<img src="docs/screenshots/phone.jpg" alt="Relay on a phone" width="300">

*Relay on a phone.*

## Quick start

Double-click the downloaded executable (`relay-windows-amd64.exe` on Windows or `relay-darwin-arm64` on macOS). On macOS you can also use the app bundle built by `scripts/package-macos-app.sh` (see [Build from source](#build-from-source)). Relay opens your browser at `http://localhost:8080` by default. On first run, select **Add media folders**, then use the visual folder picker in Settings to choose the folders you want to share. Configuration is saved for future launches. Settings and filesystem browsing are available only on the host itself, on a separate port.

If Windows Defender Firewall prompts you, allow Relay on private networks.

From another device on the same Wi-Fi, scan the terminal QR code or open the printed LAN URL. Use the Share button in the web interface to display the QR code again. If mDNS is available, `http://relay.local:8080` also works with the default hostname and port.

The Windows build is a GUI program with no console window, so it prints no QR code or URL. Find the connection addresses in **Settings → General** instead.

### Command-line alternative

Run Relay from the directory containing the downloaded executable. Both shared folders in these examples must exist.

**Windows (AMD64, Command Prompt)**

```cmd
relay-windows-amd64.exe --dir D:\Movies --dir D:\Photos
```

In PowerShell, use the following command.

```powershell
.\relay-windows-amd64.exe --dir D:\Movies --dir D:\Photos
```

**macOS (Apple Silicon)**

```sh
chmod +x relay-darwin-arm64
./relay-darwin-arm64 --dir ~/Movies --dir ~/Photos
```

## Settings

Open Settings from the web interface on the host's own browser (`http://localhost:8080`). Settings has its own port, `http://localhost:18080` by default, which accepts connections only from the host itself. The port is 10000 above Relay's port. If it is taken, Relay uses a free one, and the Settings button always opens the right one. Do not forward this port.

- **Library**: add and remove shared folders with the folder browser, or enter a path. Choose the upload folder that receives Drop files, or disable uploads. Set how many files each device uploads at the same time (3 by default, 5 at most).
- **General**: change the host name, toggle read-only mode, set or clear the access PIN, copy the connection addresses for other devices, and stop the server (**Stop Relay Server**).
- **Devices**: generate a pairing code, or pair with another Relay host. See [Federate Mac and Windows libraries](#federate-mac-and-windows-libraries).

## Library and Drop

Relay rescans the shared folders when the library is loaded, so files added or deleted on disk appear without a restart. An open page checks for changes every 30 seconds. The Refresh button forces a scan at any time.

Choose a layout at the top of each page. It is remembered for that page on that device.

- **Grid** shows large pictures.
- **List** shows one row per file with its name, folder, size and date. On Shows, it has one row per show with its folder and number of episodes. Sort it by any column.
- **Folders**, on Movies and Photos, shows the folders the files are stored in. Subfolders come first, followed by the first two rows of the folder's own files. **Expand all** and **Collapse all** open and close every folder.

Partial downloads (`.part`, `.crdownload`, `.partial`, `.download`, `.tmp` and similar), `.nfo` files, `Thumbs.db` and `desktop.ini` are hidden from the library.

Drop uploads go to the upload folder. Missing subfolders in the upload path are created. You can add files while others upload, and leave the Drop view meanwhile.

- Files up to 50 MB go first, several at a time. Larger files follow one at a time. Each file is saved as soon as it arrives. A file can be up to 20 GB.
- Files are grouped by subfolder. Each group has its own progress and can be cancelled on its own. Open a group to see and filter its files.
- Every file shows its own progress and can be cancelled, retried or removed from the list. Files that have been saved can be hidden from the list, which keeps them on the host.
- If the connection is lost, uploads continue when it is back. A file that was interrupted starts again from the beginning.
- After you reload or reopen the page in the same browser, unfinished files up to 50 MB start again by themselves. The browser keeps a temporary copy of them until they are saved or you choose **Lock session**. Copies older than 30 days are deleted when the page is next opened at the same address. Pick larger files again to continue; files the host already has are skipped. Choose **Upload anyway** to send one again.
- Phones stop uploads when the screen is locked or you switch apps. They start again when you return to the page.

Relay recognizes a file it already has by its name, size, date and subfolder. If your phone changes these when you pick a photo again, the photo is uploaded again.

## Thumbnails

Photos get thumbnails automatically. Video thumbnails need ffmpeg:

- macOS: `brew install ffmpeg`
- Windows: `winget install Gyan.FFmpeg`

Relay also finds ffmpeg when it is not on `PATH`, including Homebrew, MacPorts, WinGet, Chocolatey and Scoop locations. Installing ffmpeg while Relay is running takes effect without a restart.

Each computer makes thumbnails for its own files. Thumbnails for files on a paired device come from that device.

HEIC and AVIF photos are converted with `sips` on macOS. Elsewhere they need a recent ffmpeg.

## Playback and subtitles

Whether MKV and HEVC play depends on the browser. When Relay expects a file to fail in the current browser, the player says so and suggests an external player. Relay streams the original files without transcoding.

The player offers these external options:

- Desktop: **VLC playlist (.m3u)**, which downloads a one-entry playlist to open in VLC.
- iOS and Android: **Open in VLC**, which opens the stream link in VLC.
- macOS: **Open in IINA**, in addition to the VLC playlist.

You can also copy the stream URL into a compatible media player.

Place `.srt` or `.vtt` subtitle files beside their matching videos (for example, `Movie.mp4` and `Movie.en.srt`). Relay detects these automatically. Choose a subtitle track from the player's **CC** picker.

## Federate Mac and Windows libraries

Run Relay on both computers connected to the same Wi-Fi and open **Settings → Devices** on each host's localhost page. Pairing is one-way: the host that shows the code shares its files with the host that types it. Generate a 10-digit pairing code on the host whose library you want to share. On the other host, select the automatically discovered device (or enter its LAN URL), then enter the code within five minutes.

The library merges media from the local computer and paired devices, with host badges and a device filter. Playback streams directly from the host storing the file over your LAN. To share in both directions, pair again in the opposite direction.

**Devices** lists the paired devices in both directions. Removing a device revokes its access to this host's files and removes this host's connection to it.

### When a device's address changes

You pair once. If a paired device gets a new IP address or port, Relay finds it on the network, checks that it is the same device, saves the new address and reconnects. This usually takes a few seconds, and up to five minutes for a device that has been away for a while. Refresh the library to search immediately.

If Relay cannot find the device, use **Change address** in **Settings → Devices**. No pairing code is needed. Relay only looks on the networks the computer is directly connected to, so a device on another subnet or across a VPN always needs this.

Automatic recovery does not work when:

- mDNS is blocked, or either host runs with `--no-mdns`.
- The Wi-Fi network isolates its clients from each other, as many guest networks do.
- Relay runs in Docker with its default networking, or behind another forwarder. A forwarder's address works only if you enter it yourself.

A device that floods the network with false mDNS replies can delay recovery, but cannot take a paired device's place. A video that is playing when the address changes stops; open it again after the device reconnects.

### Upgrading paired hosts

Earlier versions sent the pairing token unencrypted. Paired hosts now recognize each other by certificate and send the token only over TLS.

1. Upgrade the hosts that share files first, then the hosts that view them. An upgraded viewer does not connect to a sharer that still runs an older version, and **Devices** says which device to update.
2. Pair the hosts again. Existing pairings keep working without this, but the first contact after upgrading trusts the old token, which someone on your network could have captured.

You also need to pair again after:

- Going back to an older version on either host.
- Deleting Relay's configuration folder, which also holds the host's certificate (`relay.identity.pem`). Keep that file private, and include it when you back up or move the configuration.

## Options

| Flag | Description |
| --- | --- |
| `--dir <path>` | Share a directory. Repeat to share multiple directories. The first run starts with no shared folders unless specified. |
| `--upload-dir <path>` | Receive Drop uploads in this directory and include it as a shared root. Defaults to the first shared root when uploads are enabled. |
| `--port <number>` | HTTP port (default `8080`). Use `0` for an available port. |
| `--pin <digits>` | Require a PIN of at least four digits. |
| `--read-only` | Disable uploads. |
| `--name <name>` | Display name (defaults to the machine hostname). |
| `--hostname <name>` | mDNS hostname (default `relay`). |
| `--config <path>` | Configuration JSON file (default `relay/relay.json` in your user configuration directory). |
| `--cache-dir <path>` | Thumbnail cache (default `relay/cache` in your user cache directory). |
| `--no-mdns` | Disable mDNS advertisement and automatic recovery of paired devices for this run. |
| `--no-open` | Skip automatically opening the local browser. |

Configuration is saved between runs. Supplying `--dir` replaces the configured share list. Keep the configuration file and thumbnail cache outside shared folders.

Relay serves browsers and media over plain HTTP on your LAN. Use it on trusted home networks with devices you trust, and avoid forwarding its port to the internet. The optional PIN restricts access but HTTP traffic is unencrypted. Only pairing and library requests between paired hosts use TLS, on the same port.

Reverse proxies in front of Relay are not supported.

## Known issues

See [docs/known-issues.md](docs/known-issues.md).

## Native Windows verification

Cross-compilation verifies buildability. Run these checks on a Windows machine to verify networking and uploads in practice.

- Start the Windows binary and allow its inbound traffic on private networks in Windows Defender Firewall.
- On a second device connected to the same Wi-Fi, open a connection address from **Settings → General** and check that the library loads and videos play and seek.
- Open the `.local` mDNS address shown in **Settings → General** on the second device. Use the LAN IP address if local name resolution is unavailable.
- Try uploading a file through Drop, then check that it appears in the upload directory. Restart with `--read-only` and verify that Drop is unavailable.
- Stop the server from **Settings → General** and check that the process exits.

## Build from source

Install the Go version specified in `go.mod`, Node.js 24, and pnpm 12. From the repository root, run the following in Bash.

```sh
cd web
pnpm install --frozen-lockfile
cd ..
./scripts/build.sh
```

The script builds the embedded frontend and produces the stripped, CGO-free executables `dist/relay-darwin-arm64` and `dist/relay-windows-amd64.exe`. The Windows executable is a GUI build.

### macOS app

`scripts/package-macos-app.sh` packages `dist/relay-darwin-arm64` into `dist/Relay.app`. The app starts `relay-server` on port 8080 with the default configuration, logs to `~/Library/Logs/Relay.log`, and opens the browser. If Relay is already running, it only opens the browser.

```sh
./scripts/package-macos-app.sh [--rebuild] [--icon path] [--install]
```

- `--rebuild`: run `scripts/build.sh` first. Without it, the script builds only when `dist/relay-darwin-arm64` is missing.
- `--icon path`: use another image for the app icon (default `assets/relay-icon.png`).
- `--install`: replace `/Applications/Relay.app` with the new bundle.

## License

Relay is released under the [MIT License](LICENSE).
