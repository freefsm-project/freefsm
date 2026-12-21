(() => {
  const dashboard = document.querySelector('.dashboard-overview');
  if (!dashboard) return;

  // Only elapsed time ticks. Entry state and all other data remain snapshots.
  let timer;
  function startTimer() {
    clearInterval(timer);
    const clock = dashboard.querySelector('[data-elapsed-ms]');
    if (!clock) return;
    const started = performance.now() - Number(clock.dataset.elapsedMs);
    const tick = () => {
      if (!clock.isConnected) return clearInterval(timer);
      const seconds = Math.floor((performance.now() - started) / 1000);
      clock.textContent = [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60]
        .map(part => String(part).padStart(2, '0')).join(':');
    };
    tick();
    timer = setInterval(tick, 1000);
  }
  startTimer();

  function hasUnresolvedAction(card) {
    return [...card.querySelectorAll('form')].some(form =>
      form.hasAttribute('data-clock-locating') ||
      ['pending', 'unknown', 'review'].includes(window.freefsmActions.state(form)));
  }

  function preventSubmit(event) {
    event.preventDefault();
    event.stopImmediatePropagation();
  }

  dashboard.addEventListener('click', async event => {
    const button = event.target.closest('[data-dashboard-refresh]');
    if (!button || button.getAttribute('aria-disabled') === 'true') return;
    const card = button.closest('[data-dashboard-widget]');
    const status = card.querySelector('.dashboard-refresh [role=status]');
    if (hasUnresolvedAction(card)) {
      if (!status.querySelector('span')) {
        const message = document.createElement('span');
        message.textContent = ' Resolve the current action before refreshing.';
        status.append(message);
      }
      return;
    }
    const url = new URL(button.dataset.dashboardRefresh, location.origin);
    if (card.querySelector('.dashboard-widget-controls')) url.searchParams.set('edit_dashboard', '1');
    button.setAttribute('aria-disabled', 'true');
    // Disable only available controls; a failed refresh keeps layout forms.
    // Also guard requestSubmit(), which can submit without a button.
    const controls = card.querySelectorAll('form button:enabled');
    controls.forEach(control => { control.disabled = true; });
    card.addEventListener('submit', preventSubmit, true);
    const previous = [...status.childNodes];
    status.textContent = 'Refreshing…';
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), 30000);
    try {
      // The fragment endpoint never redirects on success. Stop at the login
      // redirect so recovery works even if the login page cannot load.
      const response = await fetch(url, {cache: 'no-store', redirect: 'manual', signal: controller.signal});
      if (!card.isConnected) return;
      if (response.status === 401 || response.type === 'opaqueredirect') {
        window.freefsmActions.accessUnavailable(401);
        return;
      }
      if (response.status === 403 || response.status === 404) {
        if (hasUnresolvedAction(card)) return window.freefsmActions.accessUnavailable(response.status);
        card.remove();
        return;
      }
      if (!response.ok) throw new Error();
      const fragment = new DOMParser().parseFromString(await response.text(), 'text/html');
      const fresh = fragment.querySelector('[data-dashboard-widget]');
      if (fresh?.dataset.dashboardWidget !== card.dataset.dashboardWidget) throw new Error();
      if (!card.isConnected || hasUnresolvedAction(card)) return;
      const restoreFocus = document.activeElement === button;
      card.replaceWith(fresh);
      window.htmx?.process(fresh);
      if (restoreFocus) fresh.querySelector('[data-dashboard-refresh]').focus({preventScroll: true});
    } catch {
      if (!card.isConnected || hasUnresolvedAction(card)) return;
      card.replaceChildren(card.querySelector('.dashboard-card-top'), button.parentElement);
      status.textContent = 'Widget unavailable';
      button.textContent = 'Retry';
    } finally {
      clearTimeout(timeout);
      card.removeEventListener('submit', preventSubmit, true);
      controls.forEach(control => { control.disabled = false; });
      if (card.isConnected) {
        if (hasUnresolvedAction(card)) status.replaceChildren(...previous);
        button.removeAttribute('aria-disabled');
      } else if (dashboard.isConnected && card.dataset.dashboardWidget === 'clock') startTimer();
    }
  });
})();
