const liveStatus = document.getElementById('live-status');

function announce(message) {
  if (!liveStatus) return;
  liveStatus.textContent = '';
  requestAnimationFrame(() => {
    liveStatus.textContent = message;
  });
}

function initTabs(container) {
  const tabs = Array.from(container.querySelectorAll('[role="tab"]'));
  const panels = Array.from(container.querySelectorAll('[role="tabpanel"]'));

  function selectTab(nextTab, { focus = false } = {}) {
    const targetId = nextTab.id;

    for (const tab of tabs) {
      const selected = tab === nextTab;
      tab.setAttribute('aria-selected', String(selected));
      tab.tabIndex = selected ? 0 : -1;
    }

    for (const panel of panels) {
      const matches = panel.getAttribute('aria-labelledby') === targetId;
      if (matches) {
        panel.removeAttribute('hidden');
        if (!panel.querySelector('a, button, input, select, textarea')) {
          panel.setAttribute('tabindex', '0');
        } else {
          panel.removeAttribute('tabindex');
        }
      } else {
        panel.hidden = 'until-found';
        panel.removeAttribute('tabindex');
      }
    }

    nextTab.scrollIntoView({ block: 'nearest', inline: 'nearest' });

    if (focus) {
      nextTab.focus();
    }
  }

  for (const tab of tabs) {
    tab.addEventListener('click', () => selectTab(tab));

    tab.addEventListener('keydown', (event) => {
      const index = tabs.indexOf(tab);
      let nextIndex = -1;

      if (event.key === 'ArrowRight') {
        nextIndex = (index + 1) % tabs.length;
      } else if (event.key === 'ArrowLeft') {
        nextIndex = (index - 1 + tabs.length) % tabs.length;
      } else if (event.key === 'Home') {
        nextIndex = 0;
      } else if (event.key === 'End') {
        nextIndex = tabs.length - 1;
      }

      if (nextIndex !== -1) {
        event.preventDefault();
        selectTab(tabs[nextIndex], { focus: true });
      }
    });
  }

  for (const panel of panels) {
    panel.addEventListener('beforematch', () => {
      const tabId = panel.getAttribute('aria-labelledby');
      const matchingTab = tabs.find((tab) => tab.id === tabId);
      if (matchingTab) {
        selectTab(matchingTab);
      }
    });
  }
}

document.querySelectorAll('[data-tabs]').forEach(initTabs);

async function copyText(text) {
  if (navigator.clipboard && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(text);
      return;
    } catch {
      // Fall through to legacy textarea copy when Clipboard API is denied.
    }
  }

  const textarea = document.createElement('textarea');
  textarea.value = text;
  textarea.setAttribute('readonly', '');
  textarea.style.position = 'fixed';
  textarea.style.opacity = '0';
  document.body.appendChild(textarea);
  textarea.select();
  document.execCommand('copy');
  textarea.remove();
}

document.querySelectorAll('[data-copy]').forEach((button) => {
  let resetTimer;
  const label = button.querySelector('.copy-label');
  const originalLabel = label ? label.textContent : 'Copy';

  button.addEventListener('click', async () => {
    const text = button.getAttribute('data-copy');
    if (!text) return;

    try {
      await copyText(text);
      button.classList.add('is-copied');
      if (label) label.textContent = 'Copied!';
      announce('Copied command to clipboard.');

      clearTimeout(resetTimer);
      resetTimer = setTimeout(() => {
        button.classList.remove('is-copied');
        if (label) label.textContent = originalLabel;
      }, 1800);
    } catch {
      announce('Unable to copy to clipboard.');
    }
  });
});

async function detectPlatform() {
  const ua = navigator.userAgent.toLowerCase();
  const platform = (navigator.userAgentData?.platform || navigator.platform || '').toLowerCase();
  let arch = '';

  if (navigator.userAgentData?.getHighEntropyValues) {
    try {
      const hints = await navigator.userAgentData.getHighEntropyValues(['architecture']);
      arch = (hints?.architecture || '').toLowerCase();
    } catch {
      // Ignore user-agent hint errors and fall back to UA string.
    }
  }

  const isArm = arch.includes('arm') || ua.includes('arm64') || ua.includes('aarch64') || platform.includes('arm');

  if (platform.includes('win') || ua.includes('windows')) {
    return isArm ? 'windows-arm64' : 'windows-amd64';
  }
  if (platform.includes('mac') || ua.includes('mac os')) {
    return isArm ? 'darwin-arm64' : 'darwin-amd64';
  }
  if (platform.includes('linux') || ua.includes('linux')) {
    return isArm ? 'linux-arm64' : 'linux-amd64';
  }
  return null;
}

detectPlatform().then((detected) => {
  if (!detected) return;
  const card = document.querySelector(`[data-platform="${detected}"]`);
  if (card) {
    card.classList.add('is-recommended');
    const badge = document.createElement('span');
    badge.className = 'rec-badge';
    badge.textContent = 'Recommended';
    card.appendChild(badge);
  }
});
