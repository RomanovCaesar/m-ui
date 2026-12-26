/* Telegram 通知：设置页签。Token 和备份密码只写不读（telegram.go）。 */
(function () {
  'use strict';
  const bar = $('#settings-tabbar'), auth = $('#settings-pane-authentication');
  if (!bar || !auth) return;
  const tab = document.createElement('button');
  tab.type = 'button';
  tab.dataset.settingsTab = 'telegram';
  tab.innerHTML = SF('send') + '<span>Telegram</span>';
  bar.appendChild(tab);
  const pane = document.createElement('div');
  pane.className = 'settings-pane';
  pane.id = 'settings-pane-telegram';
  const row = (title, desc, control, className = '') => `<div class="setting-row"><div><strong ${title.startsWith('tg.') ? `data-i18n="${title}"></strong>` : `>${title}</strong>`}${desc ? `<p data-i18n="${desc}"></p>` : ''}</div><div class="setting-control ${className}">${control}</div></div>`;
  const toggle = (name, title, desc) => row(title, desc, `<label class="switch"><input type="checkbox" name="${name}"><span></span></label>`, 'switch-control');
  const number = (name, title, min, max) => row(title, '', `<input type="number" name="${name}" min="${min}" max="${max}" required>`);
  const section = (title, body) => `<details class="setting-section" open><summary data-i18n="${title}"></summary><div class="setting-section-body">${body}</div></details>`;
  pane.innerHTML = `<form id="telegram-form" autocomplete="off">
    ${section('tg.section', toggle('enabled', 'tg.enable', 'tg.enableDesc')
      + row('Bot Token', 'tg.tokenDesc', '<input name="token" type="password" autocomplete="new-password" spellcheck="false" dir="ltr">')
      + row('Chat ID', 'tg.chatDesc', '<input name="chatId" spellcheck="false" dir="ltr">'))}
    ${section('tg.clients', toggle('event.expiring', 'tg.expiring', 'tg.expiringDesc') + toggle('event.traffic', 'tg.traffic', 'tg.trafficDesc')
      + toggle('event.disabled', 'tg.disabled') + toggle('event.renewed', 'tg.renewed') + toggle('event.abnormal', 'tg.abnormal') + number('abnormalGB', 'tg.abnormalGB', 1, 100000))}
    ${section('tg.system', toggle('event.core', 'tg.core') + toggle('event.login', 'tg.login') + toggle('event.certificate', 'tg.certificate') + toggle('event.peers', 'tg.peers')
      + toggle('event.daily', 'tg.daily', 'tg.dailyDesc') + number('dailyHour', 'tg.dailyHour', 0, 23))}
    ${section('tg.backupSection', toggle('event.backup', 'tg.backup', 'tg.backupDesc') + number('backupDays', 'tg.backupDays', 1, 30)
      + row('tg.backupPassword', 'tg.backupPasswordDesc', '<input name="backupPassword" type="password" autocomplete="new-password">'))}
    <div class="setting-actions telegram-actions"><button type="submit" class="primary-btn" data-i18n="common.save"></button><button type="button" class="outline-btn" id="telegram-test" data-i18n="tg.test"></button></div>
  </form>`;
  auth.parentNode.insertBefore(pane, auth);
  const form = $('#telegram-form');
  const field = name => form.elements[name];
  let stored = null, dirty = false;

  function render() {
    $$('[data-i18n]', pane).forEach(item => { item.textContent = muiT(item.dataset.i18n); });
    if (!stored) return;
    field('token').placeholder = stored.tokenSet ? muiT('tg.saved') : '123456789:AA…';
    field('backupPassword').placeholder = stored.backupPasswordSet ? muiT('tg.saved') : '';
    if (dirty) return;
    for (const name of ['chatId', 'abnormalGB', 'dailyHour', 'backupDays']) field(name).value = stored[name];
    field('enabled').checked = stored.enabled;
    field('token').value = field('backupPassword').value = '';
    for (const [name, on] of Object.entries(stored.events)) field('event.' + name).checked = on;
  }

  function values() {
    const events = {};
    for (const name of Object.keys(stored.events)) events[name] = field('event.' + name).checked;
    return {enabled: field('enabled').checked, token: field('token').value.trim(), chatId: field('chatId').value.trim(), events,
      abnormalGB: Number(field('abnormalGB').value), dailyHour: Number(field('dailyHour').value), backupDays: Number(field('backupDays').value), backupPassword: field('backupPassword').value};
  }

  async function run(button, action) {
    if (!stored) return;
    button.disabled = true;
    try { await action(); } catch (error) { toast(error.message, true); } finally { button.disabled = false; }
  }

  async function load() {
    try { stored = await api('/api/telegram'); render(); } catch (error) { toast(error.message, true); }
  }

  form.addEventListener('input', () => { dirty = true; });
  form.addEventListener('change', () => { dirty = true; });
  form.onsubmit = event => {
    event.preventDefault();
    run($('[type="submit"]', form), async () => {
      stored = await api('/api/telegram', {method: 'PUT', body: JSON.stringify(values())});
      dirty = false;
      render();
      toast(muiT('tg.savedToast'));
    });
  };
  $('#telegram-test').onclick = event => run(event.currentTarget, async () => {
    await api('/api/telegram', {method: 'POST', body: JSON.stringify(values())});
    toast(muiT('tg.testSent'));
  });
  tab.addEventListener('click', () => { if (!dirty) load(); });
  tab.onclick = () => {
    $$('[data-settings-tab]').forEach(item => item.classList.toggle('active', item === tab));
    $$('.settings-pane').forEach(item => item.classList.toggle('active', item === pane));
    syncInkBars();
  };
  window.MUITelegram = {render};
  render();
})();
