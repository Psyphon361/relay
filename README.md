# Relay

An ultra-slim, single-binary media server for your home Wi-Fi. Stream movies and TV shows, browse a photo gallery, and send files back to your computer with Drop. The browser interface is embedded in the executable.

## Quick start

Double-click the downloaded executable (`relay-windows-amd64.exe` on Windows or `relay-darwin-arm64` on macOS). Relay opens your browser at `http://localhost:8080` by default. On first run, select **Add media folders**, then use the visual folder picker in Settings to choose the folders you want to share. Configuration is saved for future launches. Settings and filesystem browsing are available only through the host's local loopback address.

If Windows Defender Firewall prompts you, allow Relay on private networks.

From another device on the same Wi-Fi, scan the terminal QR code or open the printed LAN URL. Use the Share button in the web interface to display the QR code again. If mDNS is available, `http://relay.local:8080` also works with the default hostname and port.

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

## Playback and subtitles

For formats such as MKV and HEVC that your browser cannot play, use the player's VLC or IINA option, or copy its stream URL into a compatible media player. Relay streams the original files without transcoding.

Place `.srt` or `.vtt` subtitle files beside their matching videos (for example, `Movie.mp4` and `Movie.en.srt`). Relay detects these automatically. Choose a subtitle track from the player's **CC** picker.

## Federate Mac and Windows libraries

Run Relay on both computers connected to the same Wi-Fi and open **Settings → Devices** on each host's localhost page. Generate a six-digit pairing code on the host whose library you want to add. On the other host, select the automatically discovered device (or enter its LAN URL), then enter the code within five minutes.

The library merges media from the local computer and paired devices, with host badges and a device filter. Playback streams directly from the host storing the file over your LAN. Repeat the pairing in the opposite direction if you want the merged library available on both hosts.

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
| `--no-mdns` | Disable mDNS advertisement for this run. |
| `--no-open` | Skip automatically opening the local browser. |

Configuration is saved between runs. Supplying `--dir` replaces the configured share list. Keep the configuration file and thumbnail cache outside shared folders.

Relay serves plain HTTP on your LAN. Use it on trusted home networks with devices you trust, and avoid forwarding its port to the internet. The optional PIN restricts access but HTTP traffic is unencrypted.

## Native Windows verification

Cross-compilation verifies buildability. Run these checks on a Windows machine to verify networking and uploads in practice.

- Start the Windows binary and allow its inbound traffic on private networks in Windows Defender Firewall.
- On a second device connected to the same Wi-Fi, open the printed LAN URL and check that the library loads and videos play and seek.
- Open the printed `.local` mDNS URL on the second device. Use the LAN IP URL if local name resolution is unavailable.
- Try uploading a file through Drop, then check that it appears in the upload directory. Restart with `--read-only` and verify that Drop is unavailable.

## Build from source

Install the Go version specified in `go.mod`, Node.js 24, and pnpm 12. From the repository root, run the following in Bash.

```sh
cd web
pnpm install --frozen-lockfile
cd ..
./scripts/build.sh
```

The script builds the embedded frontend and produces the stripped, CGO-free executables `dist/relay-darwin-arm64` and `dist/relay-windows-amd64.exe`.
