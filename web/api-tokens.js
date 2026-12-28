/* API Token：认证页签里的列表、创建和撤销。Token 只在创建时显示一次（api_tokens.go）。 */
(() => {
  'use strict';
  const pane = $('#settings-pane-authentication');
  if (!pane) return;
  const card = document.createElement('div');
  card.innerHTML = `<details class="setting-section" open><summary data-i18n="token.title"></summary><div class="setting-section-body">
    <div class="setting-row"><div><strong data-i18n="token.title"></strong><p data-i18n="token.desc"></p></div><div class="setting-control twofa-actions"><button type="button" class="primary-btn" data-i18n="token.create"></button></div></div>
    <div class="token-list"></div>
  </div></details>`;
  pane.appendChild(card);
  const SCOPES = ['read', 'clients', 'full'], DAYS = [30, 90, 365, 0];
  let tokens = [];

  function render() {
    $$('[data-i18n]', card).forEach(item => { item.textContent = muiT(item.dataset.i18n); });
    $('.token-list', card).innerHTML = tokens.map(token => {
      const expired = token.expiresAt && token.expiresAt * 1000 <= Date.now();
      const details = [muiT('token.scope.' + token.scope), token.expiresAt ? muiT(expired ? 'token.expired' : 'token.expires', {date: muiDateTime(token.expiresAt * 1000)}) : muiT('token.noExpiry'),
        token.lastUsed ? muiT('token.lastUsed', {date: muiDateTime(token.lastUsed * 1000)}) : muiT('token.neverUsed')];
      return `<div class="token-row"><div><strong>${esc(token.name)}</strong><p${expired ? ' class="expired"' : ''}>${details.map(esc).join(' · ')}</p></div><button type="button" class="small-btn danger-icon" data-revoke="${esc(token.id)}">${esc(muiT('token.revoke'))}</button></div>`;
    }).join('');
  }

  async function load() {
    try { tokens = await api('/api/api-tokens'); render(); } catch { /* shown on the next visit */ }
  }

  function dialog(title, body, footer) {
    const box = document.createElement('div');
    box.className = 'modal-backdrop open twofa-dialog';
    box.innerHTML = `<section class="modal-panel narrow" role="dialog" aria-modal="true"><header class="modal-titlebar"><span>${esc(title)}</span></header><form class="token-form"><div class="modal-content">${body}</div><footer class="modal-footer">${footer}</footer></form></section>`;
    document.body.appendChild(box);
    return box;
  }

  function create() {
    const field = (label, control) => `<div class="field"><label>${esc(muiT(label))}</label>${control}</div>`;
    const options = list => list.map(([value, label]) => `<option value="${value}">${esc(label)}</option>`).join('');
    const box = dialog(muiT('token.create'), field('token.name', '<input name="name" maxlength="64" required autocomplete="off">')
      + field('token.scope', `<select name="scope">${options(SCOPES.map(scope => [scope, muiT('token.scope.' + scope)]))}</select>`)
      + field('token.validity', `<select name="days">${options(DAYS.map(days => [days, days ? muiT('history.days', {n: days}) : muiT('token.noExpiry')]))}</select>`)
      + field('token.password', '<input name="password" type="password" required autocomplete="current-password">'),
    `<button type="button" class="outline-btn">${esc(muiT('common.cancel'))}</button><button type="submit" class="primary-btn">${esc(muiT('common.create'))}</button>`);
    const form = $('form', box);
    $('.outline-btn', box).onclick = () => box.remove();
    form.onkeydown = event => { if (event.key === 'Escape') box.remove(); };
    form.onsubmit = async event => {
      event.preventDefault();
      const ok = $('.primary-btn', box);
      ok.disabled = true;
      try {
        const {token} = await api('/api/api-tokens', {method: 'POST', body: JSON.stringify({name: form.elements.namedItem('name').value, scope: form.elements.scope.value, days: Number(form.elements.days.value), password: form.elements.password.value})});
        box.remove();
        show(token);
        load();
      } catch (error) { toast(error.message, true); ok.disabled = false; }
    };
    form.elements.namedItem('name').focus();
  }

  function show(token) {
    const box = dialog(muiT('token.created'), `<p class="twofa-text">${esc(muiT('token.once'))}</p><code class="twofa-secret" dir="ltr">${esc(token)}</code><label class="twofa-label">${esc(muiT('token.usage'))}</label><code class="twofa-secret" dir="ltr">curl -H "Authorization: Bearer ${esc(token.slice(0, 8))}…" ${esc(location.origin + panelURL('/api/state'))}</code>`,
      `<button type="button" class="outline-btn">${esc(muiT('common.copy'))}</button><button type="submit" class="primary-btn">${esc(muiT('common.close'))}</button>`);
    $('.outline-btn', box).onclick = () => copyShareText(token, muiT('token.copied'));
    $('form', box).onsubmit = event => { event.preventDefault(); box.remove(); };
  }

  card.addEventListener('click', async event => {
    if (event.target.closest('.primary-btn')) { create(); return; }
    const token = tokens.find(item => item.id === event.target.closest('[data-revoke]')?.dataset.revoke);
    if (!token || !await muiConfirm(muiT('token.confirmRevoke', {name: token.name}), {title: muiT('token.revoke'), danger: true})) return;
    try { toast((await api('/api/api-tokens?id=' + encodeURIComponent(token.id), {method: 'DELETE'})).message); } catch (error) { toast(error.message, true); }
    load();
  });

  window.MUITokens = {render, load};
  render();
  load();
})();
