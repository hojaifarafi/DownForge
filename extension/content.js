(() => {
  let state = {
    enabled: true,
    interceptTorrent: true,
  };

  function loadState() {
    try {
      chrome.storage.local.get(
        { enabled: true, interceptTorrent: true },
        (res) => {
          if (chrome.runtime.lastError) return;
          state.enabled = Boolean(res.enabled);
          state.interceptTorrent = Boolean(res.interceptTorrent);
        }
      );
    } catch {
      // Extension context may be invalidated
    }
  }

  loadState();

  try {
    chrome.storage.onChanged.addListener((changes, areaName) => {
      if (areaName !== 'local') return;
      if (changes.enabled) {
        state.enabled = Boolean(changes.enabled.newValue);
      }
      if (changes.interceptTorrent) {
        state.interceptTorrent = Boolean(changes.interceptTorrent.newValue);
      }
    });
  } catch {
    // Ignore
  }

  function findMagnetAnchor(event) {
    if (typeof event.composedPath === 'function') {
      const path = event.composedPath();
      for (const node of path) {
        if (
          node &&
          node.tagName === 'A' &&
          typeof node.getAttribute === 'function'
        ) {
          const href = (node.getAttribute('href') || '').trim();
          if (/^magnet:/i.test(href)) {
            return href;
          }
        }
      }
    }

    if (event.target && typeof event.target.closest === 'function') {
      const anchor = event.target.closest('a[href]');
      if (anchor) {
        const href = (anchor.getAttribute('href') || '').trim();
        if (/^magnet:/i.test(href)) {
          return href;
        }
      }
    }
    return null;
  }

  function showToast(message, isError = false) {
    const existing = document.getElementById('downforge-ext-toast');
    if (existing) existing.remove();

    const toast = document.createElement('div');
    toast.id = 'downforge-ext-toast';
    toast.textContent = message;
    Object.assign(toast.style, {
      position: 'fixed',
      bottom: '20px',
      right: '20px',
      zIndex: '2147483647',
      padding: '10px 16px',
      borderRadius: '10px',
      fontFamily: '-apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif',
      fontSize: '13px',
      fontWeight: '500',
      color: '#f8fafc',
      background: isError ? '#9f1239' : '#0f172a',
      border: isError ? '1px solid #f43f5e' : '1px solid #10b981',
      boxShadow: '0 10px 25px rgba(0, 0, 0, 0.45)',
      transition: 'opacity 0.25s ease',
      opacity: '1',
    });

    (document.body || document.documentElement).appendChild(toast);
    setTimeout(() => {
      toast.style.opacity = '0';
      setTimeout(() => toast.remove(), 260);
    }, 3200);
  }

  document.addEventListener(
    'click',
    (event) => {
      if (!state.enabled || !state.interceptTorrent) return;
      if (event.defaultPrevented || event.button !== 0) return;

      const magnetHref = findMagnetAnchor(event);
      if (!magnetHref) return;

      event.preventDefault();
      event.stopPropagation();

      try {
        chrome.runtime.sendMessage(
          { action: 'HANDOVER_MAGNET', url: magnetHref },
          (response) => {
            if (chrome.runtime.lastError) {
              showToast('DownForge extension disconnected. Reload the page.', true);
              return;
            }
            if (response && !response.ok && !response.bypassed) {
              showToast(
                `DownForge offline: ${response.error || 'Could not add magnet link'}`,
                true
              );
            }
          }
        );
      } catch {
        showToast('Could not communicate with DownForge extension.', true);
      }
    },
    true
  );
})();
