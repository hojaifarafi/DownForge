# DownForge Chrome Extension

Chrome Manifest V3 extension that intercepts browser downloads (**HTTP/HTTPS files**, **`.torrent` files**, and **`magnet:` links**), hands them off to your local **DownForge** server, and opens a new **DownForge Web UI** tab.

## Features
- **HTTP/HTTPS Interception**: Captures browser file downloads before Chrome writes them to disk and forwards them to DownForge (`/api/downloads`).
- **BitTorrent Support**:
  - Intercepts `.torrent` file downloads (detecting both `.torrent` URLs and `application/x-bittorrent` MIME responses), fetches the `.torrent` metadata with your browser session, and uploads it directly to DownForge.
  - Intercepts `magnet:` link clicks directly on web pages without triggering Chrome's external protocol dialog.
- **Auto-Redirect to DownForge Web UI**: Automatically opens a new tab to your DownForge Web UI (`http://localhost:27490`) after handing off a download.
- **Context Menu**: Right-click any HTTP/HTTPS, `.torrent`, or `magnet:` link and choose **Download with DownForge**.
- **Offline Fallback**: Optionally falls back to Chrome's built-in downloader if the DownForge server is offline.
- **Popup Controls**: Shows live DownForge connection status, active count & speed, per-type interception toggles, and configurable server URL.

## Installation (Chrome / Chromium / Edge / Brave)
1. Start the DownForge server (`./downforge -port 27490` or via systemd service).
2. Open `chrome://extensions` in your browser.
3. Enable **Developer mode** (toggle in the top-right corner).
4. Click **Load unpacked** and select this `extension/` directory.
5. (Optional) Pin the **DownForge** icon to your toolbar to view live status or adjust settings.
