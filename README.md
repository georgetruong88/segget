# segget — segmented HTTP(S) download accelerator

An original, clean-room implementation of the multi-connection download technique
(the same idea used by aria2, Free Download Manager, IDM, etc.): split a file into
byte ranges, fetch each over its own connection, and dynamically re-split the
largest remaining range so fast links help drain slow ones. Standard library only.

## Build

```bash
go build -o segget .                                               # CLI, current OS
GOOS=windows GOARCH=amd64 go build -o segget.exe .                 # Windows console CLI
GOOS=windows GOARCH=amd64 go build -ldflags "-H windowsgui" -o SegGet.exe .   # Windows desktop app
```

`SegGet.exe` is a real double-click Windows application (native Win32 window built on
`user32` via `syscall` — no CGO, no toolkit, no WebView2 runtime). Double-click it to
open the window: paste URL(s), set connections, pick a save folder, click **Download**,
and watch the live status. The console `segget.exe` is the scriptable CLI; `segget -app`
also opens the native window.

## Usage

```
segget [opts] <url> [mirror-url ...]   # download (extra URLs = mirrors of the SAME file)
segget -gui [-addr host:port]          # web dashboard (default 127.0.0.1:8777)

  -o         output file (default: inferred from URL / Content-Disposition)
  -c         max parallel connections, 1..32 (default 8)
  -min       minimum bytes before a range is worth splitting (default 1 MiB)
  -H         extra request header 'Name: value' (repeatable)
  -referer   Referer header
  -cookie    Cookie header
  -user      HTTP basic-auth username
  -password  HTTP basic-auth password
  -checksum  verify output against 'algo:hex' (sha256/sha1/md5) or bare hex
  -limit     max total download rate, e.g. 2M or 500K (default unlimited)
  -grab      treat the URL as a video page: resolve media via yt-dlp and download
  -list      with -grab: list formats (single video) or videos (playlist) and exit
  -playlist  with -grab: download the entire playlist/channel (organized folder)
  -f         with -grab: pick a specific format id (see -list)
  -quality   with -grab: best|1080p|720p|480p|360p|audio (default best)
  -gui       start the web dashboard instead of a CLI download
  -addr      GUI listen address (default 127.0.0.1:8777)
```

Examples:
```bash
# simple
segget -o ubuntu.iso -c 16 https://example.com/ubuntu.iso

# authenticated download
segget -H "Authorization: Bearer TOKEN" -referer https://site/ -cookie "s=abc" https://site/file

# mirrors of the same file (connections spread across them, auto-failover)
segget -o rel.tar.gz https://m1/rel.tar.gz https://m2/rel.tar.gz https://m3/rel.tar.gz

# verify integrity after download (exit 1 on mismatch)
segget -checksum sha256:e5b844cc...dcb4d6b3e55d https://host/file
segget -checksum e5b844cc...dcb4d6b3e55d        https://host/file   # bare hex, algo inferred

# web GUI: open http://127.0.0.1:8777 in a browser
segget -gui
```

## Features

- **Auth** — arbitrary headers (`-H`, repeatable), `-referer`, `-cookie`, and HTTP basic auth (`-user`/`-password`). All are applied to every request (probe + segments).
- **Mirror mode** — list several URLs of the *same* file; segments are spread across mirrors and retries fail over to the next mirror.
- **Video link grabber** — `-grab <page-url>` resolves playable media from ~1800 sites via **yt-dlp** (YouTube, Vimeo, and the Chinese/Korean/Japanese platforms: Bilibili, Youku, iQiyi, Tencent, Niconico, Naver TV, Kakao, …). The download itself is delegated to yt-dlp (reliable for tokenized/adaptive streams, `-N` concurrency, mp4 merge via ffmpeg); segget's own multi-segment engine powers plain direct links. `-list` shows formats, `-f <id>` picks one. "Grab video" toggle in both GUIs. Requires yt-dlp on PATH or as a Python module (`python -m yt_dlp`). No DRM circumvention.
- **Playlists & channels** — `-grab -playlist <url>` downloads an entire playlist or channel into an organized `PlaylistTitle/NN - Title.mp4` tree. `-grab -list` on a playlist URL enumerates its videos. The GUI auto-detects playlist URLs and fans them out into one job per video (concurrency-capped). Works on every yt-dlp platform.
- **Quality / format picker** — `-quality best|1080p|720p|480p|360p|audio` (audio extracts mp3). In both GUIs it's a dropdown next to "Grab video", applied per video (incl. every entry of a playlist). `-f <id>` still forces an exact yt-dlp format.
- **Branded desktop app** — the native window (`SegGet.exe`) has a custom dark theme, a gradient-branded header, and an owner-drawn accent button — not the stock Win32 look. It also:
  - has a **real embedded app icon** (branded lightning bolt, shown in Explorer, taskbar, titlebar and tray),
  - **minimizes to a tray icon** (double-click to restore; balloon notifications when downloads finish),
  - has a **right-click tray menu** — Show SegGet · Open download folder · Stop all downloads · Quit, and
  - shows **aggregate progress on the Windows taskbar button** (green progress, red on error) via ITaskbarList3.

### Rebuilding the icon

The icon is baked in via `rsrc_windows_amd64.syso` (auto-linked by `go build`). To regenerate:
`python tools/mkicon.py` (writes `icon.ico`) then `tools/mkrsrc.sh` (writes the `.syso`).
- **Rate limiting** — `-limit 2M` (or `500K`, `1G`) caps the *aggregate* download rate across all connections via a shared token bucket. Omit for unlimited.
- **Checksum verification** — `-checksum sha256:…` (or sha1/md5, or bare hex with the algorithm inferred from length). The finished file is hashed and compared; a mismatch is a hard error (exit 1) and the file is kept for inspection.
- **Web GUI** — `-gui` serves a self-contained dashboard (stdlib `net/http`, no external deps): paste URL(s), pick connection count, optional checksum, watch live progress bars and a verify column. Add multiple independent downloads; each can have its own mirrors.

## How it works (the reverse-engineered architecture, reimplemented)

- **Probe** — a `Range: bytes=0-0` request learns the size and whether the server
  honors ranges (HTTP 206 + `Content-Range`). If not, falls back to one stream.
- **Initial fan-out** — the file is divided into up to `-c` equal segments, one
  goroutine ("connection") each, writing to absolute offsets via `WriteAt`
  (no temp part-files to join).
- **Adaptive work-stealing** — when a connection finishes, it splits the segment
  with the most bytes left, *only if* that remainder is ≥ 2×`-min`, and takes the
  tail. This keeps the connection count bounded while preventing fast links from
  idling behind a straggler.
- **Resume** — segment boundaries are checkpointed to `<out>.segget` (JSON) every
  second; re-running resumes from the last checkpoint and deletes it on success.
- **TLS** — HTTPS via Go's `crypto/tls` (the modern equivalent of hand-rolled
  SChannel/OpenSSL plumbing).

## Scope

This is the download **engine** only — no GUI, no browser integration, no system
traffic interception, no branding. It is a legitimate original tool, not a copy of
any product's code or assets.
