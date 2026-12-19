const DEFAULT_SETTINGS = {
  enabled: true,
  interceptHttp: true,
  interceptTorrent: true,
  serverUrl: 'http://localhost:27490',
  openNewTab: true,
  fallbackToBrowser: true,
};

const CONTEXT_MENU_ID = 'downforge-download-link';
const REQUEST_TIMEOUT_MS = 8000;

function normalizeServerUrl(rawUrl) {
  const trimmed = (rawUrl || DEFAULT_SETTINGS.serverUrl).trim();
  if (!trimmed) return DEFAULT_SETTINGS.serverUrl;
  return trimmed.replace(/\/+$/, '');
}

async function getSettings() {
  const stored = await chrome.storage.local.get(DEFAULT_SETTINGS);
  return {
    ...DEFAULT_SETTINGS,
    ...stored,
    serverUrl: normalizeServerUrl(stored.serverUrl),
  };
}

function updateBadge(enabled) {
  if (enabled) {
    chrome.action.setBadgeText({ text: '' });
  } else {
    chrome.action.setBadgeText({ text: 'OFF' });
    chrome.action.setBadgeBackgroundColor({ color: '#475569' });
  }
}

function isHttpUrl(url) {
  return /^https?:\/\//i.test(url || '');
}

function isMagnetUrl(url) {
  return /^magnet:/i.test((url || '').trim());
}

function isTorrentDownload(url, mime, filename) {
  if (mime && mime.toLowerCase().includes('bittorrent')) {
    return true;
  }
  if (filename && filename.toLowerCase().endsWith('.torrent')) {
    return true;
  }
  try {
    const parsed = new URL(url);
    if (parsed.pathname.toLowerCase().endsWith('.torrent')) {
      return true;
    }
  } catch {
    // ignore malformed URL
  }
  return false;
}

function extractBasename(filePath) {
  if (!filePath) return '';
  const parts = filePath.split(/[\\/]/);
  return parts[parts.length - 1] || '';
}

function extractTorrentFilename(url, suggestedFilename) {
  const fromSuggested = extractBasename(suggestedFilename);
  if (fromSuggested) {
    return fromSuggested.toLowerCase().endsWith('.torrent')
      ? fromSuggested
      : `${fromSuggested}.torrent`;
  }
  try {
    const parsed = new URL(url);
    const base = extractBasename(decodeURIComponent(parsed.pathname));
    if (base) {
      return base.toLowerCase().endsWith('.torrent') ? base : `${base}.torrent`;
    }
  } catch {
    // ignore
  }
  return 'download.torrent';
}

async function fetchWithTimeout(url, options = {}, timeoutMs = REQUEST_TIMEOUT_MS) {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeoutMs);
  try {
    return await fetch(url, { ...options, signal: controller.signal });
  } finally {
    clearTimeout(timer);
  }
}

async function openDownForgeTab(serverUrl) {
  const targetUrl = `${normalizeServerUrl(serverUrl)}/`;
  await chrome.tabs.create({ url: targetUrl, active: true });
}

function notify(title, message) {
  try {
    chrome.notifications.create({
      type: 'basic',
      iconUrl: 'icons/icon128.png',
      title,
      message,
    });
  } catch {
    // ignore notification errors
  }
}

async function sendHttpDownloadToDownForge(serverUrl, url, filename) {
  const payload = {
    type: 'http',
    url,
  };
  if (filename) {
    payload.name = filename;
  }

  const res = await fetchWithTimeout(`${serverUrl}/api/downloads`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });

  if (!res.ok) {
    const errBody = await res.json().catch(() => ({}));
    throw new Error(errBody.error || `DownForge rejected download (HTTP ${res.status})`);
  }
  return res.json();
}

async function sendMagnetToDownForge(serverUrl, magnetUrl) {
  const res = await fetchWithTimeout(`${serverUrl}/api/downloads`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      type: 'torrent',
      url: magnetUrl,
    }),
  });

  if (!res.ok) {
    const errBody = await res.json().catch(() => ({}));
    throw new Error(errBody.error || `DownForge rejected magnet link (HTTP ${res.status})`);
  }
  return res.json();
}

async function sendTorrentFileUrlToDownForge(serverUrl, url, suggestedFilename) {
  const torrentRes = await fetchWithTimeout(
    url,
    { credentials: 'include' },
    15000
  );
  if (!torrentRes.ok) {
    throw new Error(`Failed to fetch .torrent file (HTTP ${torrentRes.status})`);
  }

  const buffer = await torrentRes.arrayBuffer();
  const filename = extractTorrentFilename(url, suggestedFilename);
  const formData = new FormData();
  formData.append(
    'torrent',
    new Blob([buffer], { type: 'application/x-bittorrent' }),
    filename
  );

  const res = await fetchWithTimeout(`${serverUrl}/api/downloads`, {
    method: 'POST',
    body: formData,
  });

  if (!res.ok) {
    const errBody = await res.json().catch(() => ({}));
    throw new Error(errBody.error || `DownForge rejected .torrent file (HTTP ${res.status})`);
  }
  return res.json();
}

async function cancelAndEraseBrowserDownload(downloadId) {
  try {
    await chrome.downloads.cancel(downloadId);
  } catch {
    // Download may already be cancelled
  }
  try {
    await chrome.downloads.erase({ id: downloadId });
  } catch {
    // Ignore erase errors
  }
}

// Initialize defaults, badge, and context menu
async function initExtension() {
  const settings = await getSettings();
  updateBadge(settings.enabled);

  chrome.contextMenus.removeAll(() => {
    chrome.contextMenus.create({
      id: CONTEXT_MENU_ID,
      title: 'Download with DownForge',
      contexts: ['link'],
    });
  });
}

chrome.runtime.onInstalled.addListener(() => {
  initExtension();
});

chrome.runtime.onStartup.addListener(() => {
  initExtension();
});

chrome.storage.onChanged.addListener((changes, areaName) => {
  if (areaName === 'local' && changes.enabled) {
    updateBadge(Boolean(changes.enabled.newValue));
  }
});

// Intercept HTTP/HTTPS and .torrent browser downloads before Chrome saves them to disk
chrome.downloads.onDeterminingFilename.addListener((item, suggest) => {
  let suggested = false;
  const safeSuggest = () => {
    if (!suggested) {
      suggested = true;
      try {
        suggest();
      } catch {
        // Ignore if already settled
      }
    }
  };

  const downloadUrl = item.finalUrl || item.url;
  if (!isHttpUrl(downloadUrl)) {
    safeSuggest();
    return false;
  }

  (async () => {
    try {
      const settings = await getSettings();
      if (!settings.enabled) {
        safeSuggest();
        return;
      }

      // Never intercept downloads coming from the DownForge server itself
      if (downloadUrl.startsWith(settings.serverUrl)) {
        safeSuggest();
        return;
      }

      const isTorrent = isTorrentDownload(downloadUrl, item.mime, item.filename);

      if (isTorrent && !settings.interceptTorrent) {
        safeSuggest();
        return;
      }
      if (!isTorrent && !settings.interceptHttp) {
        safeSuggest();
        return;
      }

      if (isTorrent) {
        await sendTorrentFileUrlToDownForge(
          settings.serverUrl,
          downloadUrl,
          item.filename
        );
      } else {
        const cleanName = extractBasename(item.filename);
        await sendHttpDownloadToDownForge(
          settings.serverUrl,
          downloadUrl,
          cleanName
        );
      }

      await cancelAndEraseBrowserDownload(item.id);
      safeSuggest();

      if (settings.openNewTab) {
        await openDownForgeTab(settings.serverUrl);
      }
    } catch (err) {
      const settings = await getSettings().catch(() => DEFAULT_SETTINGS);
      if (settings.fallbackToBrowser) {
        safeSuggest();
        notify(
          'DownForge Unavailable',
          `Falling back to Chrome download: ${err.message}`
        );
      } else {
        await cancelAndEraseBrowserDownload(item.id);
        safeSuggest();
        notify('DownForge Handover Failed', err.message || 'Could not reach DownForge.');
      }
    }
  })();

  // Return true to tell Chrome we will call suggest() asynchronously
  return true;
});

// Handle messages from content script (magnet clicks) and popup
chrome.runtime.onMessage.addListener((message, sender, sendResponse) => {
  if (!message || !message.action) return false;

  if (message.action === 'HANDOVER_MAGNET') {
    (async () => {
      try {
        const settings = await getSettings();
        if (!settings.enabled || !settings.interceptTorrent) {
          sendResponse({ ok: false, bypassed: true });
          return;
        }

        await sendMagnetToDownForge(settings.serverUrl, message.url);

        if (settings.openNewTab) {
          await openDownForgeTab(settings.serverUrl);
        }

        sendResponse({ ok: true });
      } catch (err) {
        notify(
          'DownForge Torrent Error',
          err.message || 'Could not send magnet link to DownForge.'
        );
        sendResponse({ ok: false, error: err.message });
      }
    })();
    return true;
  }

  if (message.action === 'OPEN_WEB_UI') {
    (async () => {
      const settings = await getSettings();
      await openDownForgeTab(settings.serverUrl);
      sendResponse({ ok: true });
    })();
    return true;
  }

  return false;
});

// Context Menu: Right-click any link -> "Download with DownForge"
chrome.contextMenus.onClicked.addListener(async (info) => {
  if (info.menuItemId !== CONTEXT_MENU_ID || !info.linkUrl) return;

  const linkUrl = info.linkUrl.trim();
  const settings = await getSettings();

  try {
    if (isMagnetUrl(linkUrl)) {
      await sendMagnetToDownForge(settings.serverUrl, linkUrl);
    } else if (isHttpUrl(linkUrl)) {
      if (isTorrentDownload(linkUrl, '', '')) {
        await sendTorrentFileUrlToDownForge(settings.serverUrl, linkUrl, '');
      } else {
        await sendHttpDownloadToDownForge(settings.serverUrl, linkUrl, '');
      }
    } else {
      notify('Unsupported Link', 'DownForge supports HTTP/HTTPS, .torrent, and Magnet links.');
      return;
    }

    if (settings.openNewTab) {
      await openDownForgeTab(settings.serverUrl);
    }
  } catch (err) {
    notify(
      'DownForge Handover Failed',
      err.message || 'Make sure DownForge server is running.'
    );
  }
});
