// What became of a saved change: it is applied to the running Mihomo on its own,
// unless that would drop connections in use. Then the operator decides here.
(function () {
  'use strict';
  let shown = '';
  let timer = 0;

  const describe = pending => pending.restart
    ? muiT('apply.pendingRestart', {n: pending.connections})
    : muiT('apply.pendingDrop', {n: pending.connections, names: (pending.inbounds || []).join(', ')});

  async function poll() {
    try {
      const status = await api('/api/core/apply');
      if (app.state) app.state.coreApply = status;
      render(status);
    } catch { /* the next refresh asks again */ }
  }

  async function applyNow() {
    const button = $('#core-apply-now');
    button.disabled = true;
    try {
      render(await api('/api/core/apply', {method: 'POST'}));
      toast(muiT('apply.done'));
      await refresh();
    } catch (error) {
      toast(error.message, true);
      await poll();
    } finally {
      button.disabled = false;
    }
  }

  // render updates the banner and asks once per change.
  function render(status = app.state?.coreApply) {
    const banner = $('#core-apply-banner');
    if (!banner || !status) return;
    clearTimeout(timer);
    if (status.busy) {
      timer = setTimeout(poll, 400);
      return;
    }
    const pending = status.pending;
    banner.hidden = !pending && !status.error;
    banner.classList.toggle('pending', !!pending);
    $('strong', banner).textContent = muiT(pending ? 'apply.pending' : 'apply.failed');
    $('span', banner).textContent = pending ? describe(pending) : status.error || '';
    $('#core-apply-now').textContent = muiT(pending ? 'apply.now' : 'apply.retry');
    const key = pending ? JSON.stringify([pending.restart, pending.inbounds]) : '';
    if (key && key !== shown) {
      muiConfirm(describe(pending), {title: muiT('apply.title'), confirmText: muiT('apply.now'), cancelText: muiT('apply.later')})
        .then(accepted => { if (accepted) applyNow(); });
    }
    shown = key;
  }

  $('#core-apply-now').onclick = applyNow;
  window.MUICoreApply = {render};
})();
