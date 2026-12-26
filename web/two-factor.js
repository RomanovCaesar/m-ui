/* 两步验证：认证页签里的开启、关闭与恢复码。状态和校验都在服务端（two_factor.go）。 */
(function () {
  'use strict';
  const pane = $('#settings-pane-authentication');
  if (!pane) return;
  const card = document.createElement('div');
  card.innerHTML = `<details class="setting-section" open><summary data-i18n="twofa.title">两步验证</summary><div class="setting-section-body">
    <div class="setting-row"><div><strong id="twofa-state"></strong><p data-i18n="twofa.desc"></p></div><div class="setting-control twofa-actions" id="twofa-actions"></div></div>
  </div></details>`;
  pane.appendChild(card);
  let status = {enabled: false, recoveryLeft: 0};

  const call = (action, body = {}) => api('/api/auth/two-factor', {method: 'POST', body: JSON.stringify({action, ...body})});

  function render() {
    $('#twofa-state', card).textContent = status.enabled ? muiT('twofa.on', {n: status.recoveryLeft}) : muiT('twofa.off');
    $$('[data-i18n]', card).forEach(item => { item.textContent = muiT(item.dataset.i18n); });
    const box = $('#twofa-actions', card);
    box.replaceChildren();
    const add = (className, key, action) => {
      const button = document.createElement('button');
      button.type = 'button';
      button.className = className;
      button.textContent = muiT(key);
      button.onclick = async () => {
        button.disabled = true;
        try { await action(); } catch (error) { toast(error.message, true); } finally { button.disabled = false; }
      };
      box.appendChild(button);
    };
    if (status.enabled) {
      add('outline-btn', 'twofa.newCodes', renewCodes);
      add('danger-btn', 'twofa.disable', disable);
    } else {
      add('primary-btn', 'twofa.enable', enable);
    }
    const code = $('#credentials-form [name="code"]');
    if (code) code.closest('.setting-row').hidden = !status.enabled;
  }

  async function load() {
    try { status = await api('/api/auth/two-factor'); render(); } catch { /* shown on the next visit */ }
  }

  function dialog(title, body, footer) {
    const backdrop = document.createElement('div');
    backdrop.className = 'modal-backdrop open twofa-dialog';
    backdrop.innerHTML = `<section class="modal-panel narrow" role="dialog" aria-modal="true"><header class="modal-titlebar"><span></span></header><div class="modal-content">${body}</div><footer class="modal-footer">${footer}</footer></section>`;
    $('.modal-titlebar span', backdrop).textContent = title;
    document.body.appendChild(backdrop);
    return backdrop;
  }

  // scan shows the QR code until the app's first code was accepted.
  function scan(setup) {
    return new Promise(resolve => {
      const box = dialog(muiT('twofa.enable'),
        `<p class="twofa-text">${esc(muiT('twofa.scan'))}</p><div class="twofa-qr"><canvas></canvas></div><label class="twofa-label">${esc(muiT('twofa.secret'))}</label><code class="twofa-secret" dir="ltr">${esc(setup.secret.replace(/(.{4})/g, '$1 ').trim())}</code><label class="twofa-label" for="twofa-code">${esc(muiT('twofa.appCode'))}</label><input id="twofa-code" class="mui-dialog-input" inputmode="numeric" autocomplete="one-time-code" maxlength="7" dir="ltr">`,
        `<button type="button" class="outline-btn">${esc(muiT('common.cancel'))}</button><button type="button" class="primary-btn">${esc(muiT('common.confirm'))}</button>`);
      new QRious({element: $('canvas', box), value: setup.uri, size: 220, level: 'M', background: 'white', foreground: 'black', padding: 12});
      const field = $('#twofa-code', box);
      const close = value => { box.remove(); resolve(value); };
      const submit = async () => {
        const ok = $('.primary-btn', box);
        ok.disabled = true;
        try { close(await call('enable', {code: field.value})); }
        catch (error) { toast(error.message, true); field.select(); ok.disabled = false; }
      };
      $('.outline-btn', box).onclick = () => close(null);
      $('.primary-btn', box).onclick = submit;
      field.onkeydown = event => { if (event.key === 'Enter') { event.preventDefault(); submit(); } else if (event.key === 'Escape') close(null); };
      field.focus();
    });
  }

  function showCodes(codes) {
    const box = dialog(muiT('twofa.recoveryTitle'),
      `<p class="twofa-text">${esc(muiT('twofa.recoveryText'))}</p><div class="twofa-codes" dir="ltr">${codes.map(code => `<code>${esc(code)}</code>`).join('')}</div><p class="twofa-text">${esc(muiT('twofa.lost'))}</p>`,
      `<button type="button" class="outline-btn" data-copy>${esc(muiT('common.copy'))}</button><button type="button" class="outline-btn" data-save>${esc(muiT('common.download'))}</button><button type="button" class="primary-btn">${esc(muiT('common.close'))}</button>`);
    $('[data-copy]', box).onclick = () => copyShareText(codes.join('\n'), muiT('twofa.copied'));
    $('[data-save]', box).onclick = () => downloadText('m-ui-recovery-codes.txt', codes.join('\n') + '\n');
    $('.primary-btn', box).onclick = () => box.remove();
  }

  async function enable() {
    const password = await muiPrompt(muiT('twofa.password'), '', {title: muiT('twofa.enable'), type: 'password'});
    if (password === null) return;
    const result = await scan(await call('setup', {password}));
    if (!result) return;
    status = result;
    render();
    toast(muiT('twofa.enabled'));
    showCodes(result.recovery);
  }

  async function renewCodes() {
    const code = await muiPrompt(muiT('twofa.code'), '', {title: muiT('twofa.newCodes')});
    if (code === null) return;
    status = await call('recovery', {code});
    render();
    showCodes(status.recovery);
  }

  async function disable() {
    const password = await muiPrompt(`${muiT('twofa.confirmDisable')}\n${muiT('twofa.password')}`, '', {title: muiT('twofa.disable'), type: 'password'});
    if (password === null) return;
    const code = await muiPrompt(muiT('twofa.code'), '', {title: muiT('twofa.disable')});
    if (code === null) return;
    status = await call('disable', {password, code});
    render();
    toast(muiT('twofa.disabled'));
  }

  window.MUITwoFactor = {render};
  render();
  load();
})();
