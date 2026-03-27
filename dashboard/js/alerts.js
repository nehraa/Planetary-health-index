/**
 * PLANETARY HEALTH INDEX — Alert System
 * Manages scrolling ticker, browser notifications, sound alerts,
 * and the floating badge counter.
 */

const AlertSystem = (() => {
  'use strict';

  let soundEnabled = false;
  let notifEnabled = false;
  let alertCount = 0;
  let criticalAlerts = [];

  // --- Audio Context for alert sound ---
  let audioCtx = null;

  function playAlertSound() {
    if (!soundEnabled) return;
    try {
      if (!audioCtx) audioCtx = new (window.AudioContext || window.webkitAudioContext)();
      const osc = audioCtx.createOscillator();
      const gain = audioCtx.createGain();
      osc.connect(gain);
      gain.connect(audioCtx.destination);
      osc.type = 'sine';
      osc.frequency.setValueAtTime(880, audioCtx.currentTime);
      osc.frequency.exponentialRampToValueAtTime(440, audioCtx.currentTime + 0.3);
      gain.gain.setValueAtTime(0.15, audioCtx.currentTime);
      gain.gain.exponentialRampToValueAtTime(0.001, audioCtx.currentTime + 0.5);
      osc.start(audioCtx.currentTime);
      osc.stop(audioCtx.currentTime + 0.5);
    } catch (e) { /* silent fail */ }
  }

  // --- Browser Notifications ---
  function requestNotificationPermission() {
    if (!('Notification' in window)) return;
    Notification.requestPermission().then(perm => {
      notifEnabled = perm === 'granted';
    });
  }

  function sendBrowserNotification(title, body) {
    if (!notifEnabled || document.hasFocus()) return;
    try {
      new Notification(title, {
        body,
        icon: 'data:image/svg+xml,<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><text y=".9em" font-size="90">🌍</text></svg>',
        tag: 'phi-alert',
        renotify: true
      });
    } catch (e) { /* silent fail */ }
  }

  // --- Ticker ---
  function initTicker() {
    const tickerEl = document.getElementById('ticker-content');
    if (!tickerEl) return;

    if (!tickerEl.children.length) {
      setTickerItems([]);
      return;
    }

    const html = tickerEl.innerHTML;
    tickerEl.innerHTML = html + html;
  }

  function addTickerItem(text, severity) {
    const tickerEl = document.getElementById('ticker-content');
    if (!tickerEl) return;

    const item = document.createElement('span');
    item.className = `ticker-item ${severity}`;
    item.innerHTML = text;
    tickerEl.appendChild(item);
    tickerEl.appendChild(item.cloneNode(true)); // duplicate for loop

    // Mark ticker bar as critical
    const bar = document.querySelector('.ticker-bar');
    if (bar && severity === 'critical') {
      bar.classList.add('critical');
    }
  }

  function setTickerItems(items) {
    const tickerEl = document.getElementById('ticker-content');
    if (!tickerEl) return;

    const bar = document.querySelector('.ticker-bar');
    if (bar) {
      bar.classList.remove('critical');
    }

    const entries = Array.isArray(items) && items.length
      ? items
      : [{ text: 'No high-severity anomalies reported in the latest live fetch.', severity: 'warning' }];

    const html = entries.map((entry) => {
      const severity = entry.severity || 'warning';
      if (bar && severity === 'critical') {
        bar.classList.add('critical');
      }
      return `<span class="ticker-item ${severity}">${entry.text}</span>`;
    }).join('');

    tickerEl.innerHTML = html + html;
  }

  // --- Badge Counter ---
  function updateBadge(count) {
    alertCount = count;
    const badge = document.getElementById('alert-badge');
    const btn = document.getElementById('sound-toggle');
    if (badge) {
      badge.textContent = count;
      badge.style.display = count > 0 ? 'flex' : 'none';
    }
    if (btn && count > 0) {
      btn.classList.add('active');
    }
  }

  // --- Add Anomaly Alert ---
  function addAlert(anomaly) {
    alertCount++;
    updateBadge(alertCount);

    if (anomaly.severity === 'critical') {
      criticalAlerts.push(anomaly);
      playAlertSound();
      sendBrowserNotification(
        `🔴 CRITICAL: ${anomaly.title}`,
        `${anomaly.region} — ${anomaly.description || ''}`
      );

      // Flash the page border
      document.body.style.boxShadow = 'inset 0 0 60px rgba(255, 45, 45, 0.3)';
      setTimeout(() => {
        document.body.style.boxShadow = 'none';
      }, 2000);
    }
  }

  // --- Toggle Sound ---
  function toggleSound() {
    soundEnabled = !soundEnabled;
    const btn = document.getElementById('sound-toggle');
    if (btn) {
      btn.classList.toggle('active', soundEnabled);
      btn.title = soundEnabled ? 'Sound ON' : 'Sound OFF';
    }
    if (soundEnabled && !audioCtx) {
      // Initialize audio context on user gesture
      audioCtx = new (window.AudioContext || window.webkitAudioContext)();
    }
  }

  // --- Init ---
  function init() {
    initTicker();

    const soundBtn = document.getElementById('sound-toggle');
    if (soundBtn) soundBtn.addEventListener('click', toggleSound);

    const notifBtn = document.getElementById('notif-toggle');
    if (notifBtn) notifBtn.addEventListener('click', () => {
      requestNotificationPermission();
    });
  }

  return { init, addTickerItem, addAlert, updateBadge, toggleSound, sendBrowserNotification, setTickerItems };
})();

// Auto-init when DOM is ready
if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', AlertSystem.init);
} else {
  AlertSystem.init();
}
