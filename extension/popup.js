const DEFAULT_SETTINGS = {
  enabled: true,
  interceptHttp: true,
  interceptTorrent: true,
  serverUrl: 'http://localhost:27490',
  openNewTab: true,
  fallbackToBrowser: true,
};

const el = {
  statusBadge: document.getElementById('statusBadge'),
  statusText: document.getElementById('statusText'),
  statsCard: document.getElementById('statsCard'),
  statActive: document.getElementById('statActive'),
  statCompleted: document.getElementById('statCompleted'),
  statSpeed: document.getElementById('statSpeed'),
  toggleEnabled: document.getElementById('toggleEnabled'),
  toggleHttp: document.getElementById('toggleHttp'),
  toggleTorrent: document.getElementById('toggleTorrent'),
  toggleOpenTab: document.getElementById('toggleOpenTab'),
  toggleFallback: document.getElementById('toggleFallback'),
  subToggles: document.getElementById('subToggles'),
  serverUrlInput: document.getElementById('serverUrlInput'),
  saveUrlBtn: document.getElementById('saveUrlBtn'),
  saveMessage: document.getElementById('saveMessage'),
  openUiBtn: document.getElementById('openUiBtn'),
};

function normalizeServerUrl(raw) {
  const trimmed = (raw || '').trim();
  if (!trimmed) return DEFAULT_SETTINGS.serverUrl;
  return trimmed.replace(/\/+$/, '');
}

function formatSpeed(bytesPerSec) {
  if (!bytesPerSec || bytesPerSec <= 0) return '0 B/s';
  const k = 1024;
  const sizes = ['B/s', 'KB/s', 'MB/s', 'GB/s'];
  const i = Math.min(Math.floor(Math.log(bytesPerSec) / Math.log(k)), sizes.length - 1);
  return `${(bytesPerSec / Math.pow(k, i)).toFixed(i === 0 ? 0 : 1)} ${sizes[i]}`;
}

function setStatus(state, text) {
  el.statusBadge.className = `status-badge status-${state}`;
  el.statusText.textContent = text;
}

async function checkServer(serverUrl) {
  setStatus('checking', 'Checking...');
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), 3000);

  try {
    const res = await fetch(`${normalizeServerUrl(serverUrl)}/api/stats`, {
      signal: controller.signal,
    });
    if (!res.ok) throw new Error('Server error');
    const stats = await res.json();

    setStatus('online', 'Connected');
    el.statActive.textContent = String(stats.active_downloads || 0);
    el.statCompleted.textContent = String(stats.completed_downloads || 0);
    el.statSpeed.textContent = formatSpeed(stats.total_download_speed || 0);
    el.statsCard.classList.remove('hidden');
  } catch {
    setStatus('offline', 'Offline');
    el.statsCard.classList.add('hidden');
  } finally {
    clearTimeout(timer);
  }
}

function showSaveMessage(msg, isError = false) {
  el.saveMessage.textContent = msg;
  el.saveMessage.classList.remove('hidden', 'error');
  if (isError) el.saveMessage.classList.add('error');
  setTimeout(() => {
    el.saveMessage.classList.add('hidden');
  }, 2500);
}

async function loadUI() {
  const settings = await chrome.storage.local.get(DEFAULT_SETTINGS);

  el.toggleEnabled.checked = Boolean(settings.enabled);
  el.toggleHttp.checked = Boolean(settings.interceptHttp);
  el.toggleTorrent.checked = Boolean(settings.interceptTorrent);
  el.toggleOpenTab.checked = Boolean(settings.openNewTab);
  el.toggleFallback.checked = Boolean(settings.fallbackToBrowser);
  el.serverUrlInput.value = normalizeServerUrl(settings.serverUrl);

  el.subToggles.classList.toggle('disabled', !settings.enabled);

  await checkServer(settings.serverUrl);
}

function bindEvents() {
  el.toggleEnabled.addEventListener('change', async () => {
    const enabled = el.toggleEnabled.checked;
    el.subToggles.classList.toggle('disabled', !enabled);
    await chrome.storage.local.set({ enabled });
  });

  el.toggleHttp.addEventListener('change', async () => {
    await chrome.storage.local.set({ interceptHttp: el.toggleHttp.checked });
  });

  el.toggleTorrent.addEventListener('change', async () => {
    await chrome.storage.local.set({ interceptTorrent: el.toggleTorrent.checked });
  });

  el.toggleOpenTab.addEventListener('change', async () => {
    await chrome.storage.local.set({ openNewTab: el.toggleOpenTab.checked });
  });

  el.toggleFallback.addEventListener('change', async () => {
    await chrome.storage.local.set({ fallbackToBrowser: el.toggleFallback.checked });
  });

  const saveUrl = async () => {
    const raw = el.serverUrlInput.value.trim();
    try {
      const parsed = new URL(raw);
      if (!/^https?:$/.test(parsed.protocol)) {
        throw new Error('URL must start with http:// or https://');
      }
      const clean = normalizeServerUrl(raw);
      el.serverUrlInput.value = clean;
      await chrome.storage.local.set({ serverUrl: clean });
      showSaveMessage('Server URL saved.');
      await checkServer(clean);
    } catch {
      showSaveMessage('Enter a valid http:// or https:// URL.', true);
    }
  };

  el.saveUrlBtn.addEventListener('click', saveUrl);
  el.serverUrlInput.addEventListener('keydown', (e) => {
    if (e.key === 'Enter') saveUrl();
  });

  el.openUiBtn.addEventListener('click', () => {
    chrome.runtime.sendMessage({ action: 'OPEN_WEB_UI' });
  });
}

document.addEventListener('DOMContentLoaded', () => {
  bindEvents();
  loadUI();
});
