# ⚡ DownForge

**DownForge** is a modern, modular, self-hosted download manager built with **Go** and **React**. Designed to run smoothly as a background production service on **Linux** (installed in `/opt/downforge` via `.deb` package or `systemd`) and **Windows**, it provides a responsive browser-based Web UI at **`http://localhost:27490`**.

It seamlessly manages **HTTP/HTTPS** and **BitTorrent** downloads, supports **seeding and creating shareable torrents**, includes a **built-in folder & file picker** that remembers your last download folder, and ships with a **Chrome Extension** to intercept browser downloads automatically.

---

## 🌟 Key Features

- **Dual-Engine Downloader**:
  - **HTTP/HTTPS**: Supports chunked downloads, pause/resume via HTTP `Range` headers, automatic filename extraction from `Content-Disposition`, HTTP status validation, and atomic `.part` file handling.
  - **BitTorrent**: Powered by [`github.com/anacrolix/torrent`](https://github.com/anacrolix/torrent). Supports Magnet URIs, `.torrent` file uploads, DHT, PEX, peer tracking, piece verification, and multi-file torrents.
- **Seeding & Live Upload/Speed Controls**:
  - Automatically seeds completed torrents (`Seeding` status & filter tab) and resumes seeding across restarts.
  - Real-time Settings controls (applied immediately without restarting):
    - **Seed Torrents After Completion** toggle.
    - **Disable Torrent Uploading (No-Upload / Leech-Only Mode)** toggle.
    - **Download Speed Limit (KB/s)** and **Upload Speed Limit (KB/s)**.
- **Create & Share Torrents**:
  - Pick any local file or folder from the Web UI (**Share Torrent** button) to generate a `.torrent` file and `magnet:` URI (supports default open trackers, custom trackers, comments, and private torrents).
  - Starts seeding directly from the original file/folder without duplicating data.
  - One-click **Copy Magnet Link** and **Download `.torrent` File** actions directly on torrent cards.
- **Interactive Folder Picker & Last-Folder Persistence**:
  - Select download directories visually without typing paths — includes quick shortcuts (`Default`, `Downloads`, `Home`, `Desktop`, `Documents`, `Videos`, `Root`/drives), clickable breadcrumbs, directory filtering, hidden-folder toggle, inline **New Folder** creation, and an optional native OS folder dialog.
  - Automatically saves the **last selected download folder** as your new default folder in `config.json`.
- **Real-Time Web UI**:
  - Dark-themed React (Vite + Tailwind CSS + Lucide Icons) interface at `http://localhost:27490`.
  - Live progress bars, ETA, download/upload speeds, uploaded byte counters, peer counts, and **download dates** (with start/completion timestamps on hover).
  - Search and filter tabs (`All`, `Downloading`, `Seeding`, `Completed`, `Paused`, `Torrents`, `HTTP/S`).
  - Instant updates over **WebSockets** (`/ws`) with automatic reconnection.
- **Chrome Extension (Manifest V3)**:
  - Intercepts browser **HTTP/HTTPS downloads**, **`.torrent` files** (including dynamic `application/x-bittorrent` links), and **`magnet:` link clicks**, hands them over to DownForge, and automatically opens a new DownForge Web UI tab.
  - Right-click **Download with DownForge** context menu, live status/speed popup, per-type toggles, configurable server URL, and optional fallback to Chrome when DownForge is offline.
- **Production-Ready Packaging & Persistence**:
  - Runs on uncommon default port **`27490`** to avoid port conflicts.
  - Pure-Go SQLite database (`modernc.org/sqlite`) in WAL mode — zero CGO required.
  - Debian `.deb` package builder (`make deb`) and Linux `systemd` service installing cleanly into **`/opt/downforge`**, plus Windows service installer script.

---

## 📁 Project Structure

```
DownForge/
├── cmd/
│   └── downforge/
│       └── main.go                  # Entrypoint, CLI flags, static UI discovery, graceful shutdown
├── internal/
│   ├── api/                         # HTTP REST & WebSocket transport layer
│   │   ├── router.go                # Chi router, CORS (incl. browser extensions), SPA static serving
│   │   ├── handlers.go              # REST handlers (downloads, settings, torrent creation/export)
│   │   ├── folders.go               # Folder/file browser, folder creation, native OS dialog
│   │   ├── websocket.go             # Gorilla WebSocket hub & real-time broadcasting
│   │   └── api_test.go              # REST API, folder, CORS, and torrent sharing tests
│   ├── config/
│   │   └── config.go                # Config struct, defaults (port 27490), JSON persistence
│   ├── db/
│   │   ├── db.go                    # SQLite connection, WAL pragmas, schema migrations
│   │   ├── models.go                # DownloadItem, DownloadStatus (incl. seeding), GlobalStats
│   │   ├── repository.go            # SQLite CRUD operations
│   │   └── repository_test.go       # Database unit tests
│   ├── downloader/
│   │   ├── manager.go               # Orchestrates HTTP & Torrent engines, seeding, .torrent storage
│   │   ├── item.go                  # Unified Snapshot DTO, progress & ETA helpers
│   │   ├── http/
│   │   │   ├── client.go            # Resumable HTTP/HTTPS Range downloader & speed tracker
│   │   │   └── client_test.go       # HTTP download unit tests
│   │   └── torrent/
│   │       ├── client.go            # anacrolix/torrent engine, rate limiters, seeding & creation
│   │       └── client_test.go       # Magnet, .torrent validation & torrent creation tests
│   └── service/
│       └── service.go               # Linux systemd unit generator & /opt/downforge installer
├── web/                             # React Frontend (Vite + Tailwind CSS)
│   ├── src/
│   │   ├── components/
│   │   │   ├── Navbar.jsx           # Top bar with live speeds, Share Torrent, Add Download, Settings
│   │   │   ├── StatsOverview.jsx    # Summary cards (active, seeding, completed, paused, speeds)
│   │   │   ├── DownloadList.jsx     # Filter tabs & search bar
│   │   │   ├── DownloadItem.jsx     # Download/seeding card with date, speeds, share/export actions
│   │   │   ├── AddDownloadModal.jsx # Add HTTP/Magnet/.torrent modal with visual folder selector
│   │   │   ├── ShareTorrentModal.jsx# Create & share local file/folder as torrent + magnet link
│   │   │   ├── FolderPickerModal.jsx# Built-in folder/file browser with shortcuts & New Folder
│   │   │   ├── SettingsModal.jsx    # Default folder, port, seeding, no-upload, speed limits, DHT/PEX
│   │   │   └── DeleteConfirmModal.jsx
│   │   ├── hooks/useWebSocket.js    # Real-time WebSocket hook
│   │   ├── services/api.js          # REST client & formatting utilities (bytes, speed, ETA, date)
│   │   └── App.jsx                  # Main dashboard
│   ├── package.json
│   └── vite.config.js
├── extension/                       # Chrome Extension (Manifest V3)
│   ├── manifest.json                # MV3 manifest
│   ├── background.js                # Intercepts HTTP/S & .torrent downloads, context menu, tab redirect
│   ├── content.js                   # Intercepts magnet: link clicks
│   ├── popup.html / popup.css / popup.js # Extension popup UI & settings
│   ├── icons/                       # 16, 32, 48, 128px PNG icons
│   └── README.md                    # Extension-specific guide
├── scripts/
│   ├── build-deb.sh                 # Debian (.deb) package builder (installs to /opt/downforge)
│   ├── downforge.service            # Systemd unit template (/opt/downforge)
│   ├── install-service.sh           # Linux systemd installer script (/opt/downforge)
│   └── install-service-windows.ps1  # Windows service installer script
├── Makefile                         # Build, run, test, and .deb packaging targets
├── go.mod / go.sum
└── README.md
```

---

## 🚀 Quick Start

### Prerequisites
- **Go**: 1.22+ installed
- **Node.js**: 18+ and `npm` installed

### Build & Run with Make
```bash
# Build React frontend and Go binary, then start the server on port 27490
make run
```
Open your browser at: 👉 **[http://localhost:27490](http://localhost:27490)**

### CLI Flags
```bash
./downforge [flags]
  -port int        HTTP server port (default 27490)
  -host string     HTTP server bind host (default "0.0.0.0")
  -dir string      Override default download directory
  -db string       Override SQLite database path
  -service string  Linux service action: install | uninstall
```

---

## 🛠️ Development Mode

Run backend and frontend with Vite hot-reloading:

```bash
# Terminal 1: Backend
go run ./cmd/downforge -port 27490

# Terminal 2: React UI (Vite dev server on http://localhost:5173, proxying /api and /ws to :27490)
cd web && npm install && npm run dev
```

---

## 🧩 Chrome Extension Setup

DownForge includes a Manifest V3 Chrome/Chromium/Brave/Edge extension in [`extension/`](extension/) (or `/opt/downforge/extension/` when installed via `.deb` / Linux installer):

1. Ensure DownForge is running (`http://localhost:27490`).
2. Open `chrome://extensions` in your browser.
3. Enable **Developer mode** (top-right toggle).
4. Click **Load unpacked** and select `extension/` (or `/opt/downforge/extension`).
5. Click the **DownForge** toolbar icon to verify connection status, toggle HTTP/S or Torrent/Magnet interception, or change the server URL.

When enabled, clicking any downloadable HTTP/HTTPS file, `.torrent` file, or `magnet:` link hands the download off to DownForge and opens a new DownForge Web UI tab automatically.

---

## 🐧 Running as a Linux Service (`/opt/downforge`)

DownForge installs all application files into **`/opt/downforge`** and runs as a `systemd` service on port **`27490`**.

### Method 1: Build & Install Debian Package (`.deb`) (Recommended on Debian/Ubuntu)
```bash
# Build dist/downforge_1.0.0_<arch>.deb
make deb
# Optional overrides:
# VERSION=1.0.0 ARCH=arm64 ./scripts/build-deb.sh

# Install the package
sudo apt install ./dist/downforge_1.0.0_amd64.deb
```

**Installed Layout:**
- Binary, React UI & Chrome Extension: `/opt/downforge/` (`downforge`, `web/dist/`, `extension/`)
- CLI Symlink: `/usr/bin/downforge`
- Systemd Unit: `/lib/systemd/system/downforge.service`
- Desktop Launcher & Icon: `/usr/share/applications/downforge.desktop`

### Method 2: Installation Script
```bash
sudo ./scripts/install-service.sh
```
Builds the UI and binary, installs them into `/opt/downforge`, creates `/usr/local/bin/downforge`, and enables `downforge.service`.

### Method 3: Built-in CLI Installer
```bash
make build
sudo ./downforge -service install
```

### Managing the Service
```bash
sudo systemctl status downforge.service
sudo systemctl start|stop|restart downforge.service
journalctl -u downforge.service -f
```

---

## 🪟 Running as a Windows Service

1. Open PowerShell as **Administrator**.
2. Run:
```powershell
powershell -ExecutionPolicy Bypass -File .\scripts\install-service-windows.ps1
```
This compiles `downforge.exe`, registers the Windows service on port `27490` (via `nssm` or `New-Service`), and starts it.

---

## 💾 Data & Configuration Storage

DownForge stores persistent runtime state in the service user's `.downforge` directory:

- **Standard user / `sudo apt install` on Linux**: `/home/<user>/.downforge/`
  - `config.json` — Port, default/last-used download folder, seeding, no-upload, speed limits, DHT/PEX.
  - `downforge.db` — SQLite database (WAL mode) storing download history, progress, and timestamps.
  - `torrents/` — Saved `.torrent` metainfo files for resuming, seeding, and exporting.
- **Headless / root-only Debian installs (fallback `downforge` user)**: `/var/lib/downforge/.downforge/`
- **Default downloads folder**: `~/Downloads/DownForge` (automatically updated whenever you select a new folder in the UI).

---

## 🔌 REST API Reference

| Method | Endpoint | Description |
|---|---|---|
| `GET` | `/api/downloads` | List all downloads & seeding torrents with live snapshots |
| `GET` | `/api/downloads/{id}` | Get snapshot for a single download |
| `POST` | `/api/downloads` | Add HTTP/Magnet (JSON) or `.torrent` upload (multipart); saves `save_dir` as default |
| `GET` | `/api/downloads/{id}/torrent` | Download/export the `.torrent` metainfo file for sharing |
| `POST` | `/api/downloads/{id}/pause` | Pause an active download or seeding torrent |
| `POST` | `/api/downloads/{id}/resume` | Resume a paused download or start seeding a completed torrent |
| `DELETE` | `/api/downloads/{id}` | Delete entry (`?deleteFiles=true` to also delete files from disk) |
| `POST` | `/api/torrents/create` | Create a `.torrent` & magnet link from a local file/folder and start seeding |
| `GET` | `/api/stats` | Global counts (active, seeding, completed, paused, failed) & total speeds |
| `GET` | `/api/settings` | Read application settings |
| `PUT` | `/api/settings` | Update settings & apply rate limits / seeding / no-upload live |
| `GET` | `/api/folders` | Browse server folders (`?path=...&showHidden=false&includeFiles=false`) |
| `POST` | `/api/folders` | Create a new subfolder (`{"parent_path": "...", "name": "..."}`) |
| `POST` | `/api/select-folder` | Open native OS folder dialog (when desktop environment is available) |
| `POST` | `/api/open-folder` | Open a local folder in the OS file manager |

### cURL Examples

**Add HTTP/HTTPS Download:**
```bash
curl -X POST http://localhost:27490/api/downloads \
  -H "Content-Type: application/json" \
  -d '{"type": "http", "url": "https://example.com/file.zip"}'
```

**Add Magnet Link:**
```bash
curl -X POST http://localhost:27490/api/downloads \
  -H "Content-Type: application/json" \
  -d '{"type": "torrent", "url": "magnet:?xt=urn:btih:..."}'
```

**Upload `.torrent` File:**
```bash
curl -X POST http://localhost:27490/api/downloads \
  -F "torrent=@/path/to/download.torrent"
```

**Create & Share a Torrent from a Local File or Folder:**
```bash
curl -X POST http://localhost:27490/api/torrents/create \
  -H "Content-Type: application/json" \
  -d '{"path": "/home/user/Downloads/my-file.iso", "comment": "Shared via DownForge"}'
```

---

## 📡 WebSocket Real-Time API (`/ws`)

Connect to `ws://localhost:27490/ws` for live JSON broadcasts:
```json
{
  "event": "progress",
  "payload": [
    {
      "id": "c1f7b889-40b4-4b57-a9a3-5c210ab2851a",
      "name": "ubuntu-24.04-desktop-amd64.iso",
      "type": "torrent",
      "source": "magnet:?xt=...",
      "save_path": "/home/user/Downloads/DownForge/ubuntu.iso",
      "total_bytes": 6053871616,
      "downloaded_bytes": 6053871616,
      "uploaded_bytes": 524288000,
      "progress": 100,
      "download_speed": 0,
      "upload_speed": 450000,
      "eta": -1,
      "status": "seeding",
      "peers": 14,
      "magnet_uri": "magnet:?xt=urn:btih:...",
      "has_torrent_file": true,
      "created_at": "2026-12-19T08:15:00Z",
      "completed_at": "2026-12-19T08:22:10Z"
    }
  ]
}
```

Broadcasted events:
- `"progress"`: Live list of download & seeding snapshots (every 1s)
- `"stats"`: Global counts (`active`, `seeding`, `completed`, `paused`, `failed`) & total speeds (every 1s)
- `"added"`, `"metadata_resolved"`, `"completed"`, `"seeding"`, `"paused"`, `"resumed"`, `"deleted"`, `"error"`

---

## 🧪 Testing

```bash
make test
```

---

## 📄 License

MIT License. Designed and crafted for high-performance self-hosted downloading.
