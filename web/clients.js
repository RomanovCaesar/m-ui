/* 客户端总览：所有入站的客户端放在一张表里，可搜索、筛选、排序和批量操作。
 * 批量操作走 /api/clients/bulk（clients_bulk.go），一次保存、一次重载。 */
(() => {
  'use strict';
  const root = $('#clients-root');
  if (!root) return;
  const view = {query: '', status: 'all', inbound: '', sort: 'name', page: 1, selected: new Set(), recent: {}, recentAt: 0};
  const STATUSES = ['all', 'online', 'active', 'depleting', 'ended', 'disabled'];
  const SORTS = ['name', 'usage', 'recent', 'expiry'];
  const BULK = ['extend', 'add-traffic', 'reset-traffic', 'enable', 'disable', 'copy', 'delete'];
  const ICONS = {extend: 'calendar', 'add-traffic': 'plus', 'reset-traffic': 'reload', enable: 'check-circle', disable: 'poweroff', copy: 'copy', delete: 'delete'};

  root.innerHTML = `<div class="inbounds-workspace"><div class="inbounds-card">
    <div class="clients-filterbar">
      <input class="inbounds-search" id="clients-search" type="search" autocomplete="off">
      <select id="clients-status"></select><select id="clients-inbound"></select><select id="clients-sort"></select>
      <span class="clients-count" id="clients-count"></span>
    </div>
    <div class="clients-bulkbar" id="clients-bulkbar" hidden></div>
    <div class="inbounds-table-wrap"><div id="clients-table"></div></div>
  </div></div>`;

  const inbounds = () => app.state?.state?.inbounds || [];
  const inboundName = inbound => inbound.notes || inbound.name;
  const used = client => Number(client.traffic?.up || 0) + Number(client.traffic?.down || 0);
  const keyOf = row => `${row.inbound.id}:${row.client.id}`;
  const recentOf = key => (view.recent[key] || [0, 0]).reduce((sum, value) => sum + value, 0);
  const find = key => {
    const [inboundId, clientId] = key.split(':');
    const inbound = inbounds().find(item => item.id === inboundId);
    const client = (inbound?.clients || []).find(item => item.id === clientId);
    return client ? {inbound, client} : null;
  };
  const allRows = () => inbounds().flatMap(inbound => (inbound.clients || []).map(client => ({inbound, client})));

  function rows() {
    const query = view.query.trim().toLowerCase();
    const list = allRows().filter(row => {
      const {inbound, client} = row;
      if (view.inbound && inbound.id !== view.inbound) return false;
      if (query && !`${client.name} ${client.username} ${client.notes || ''} ${inbound.name} ${inbound.notes || ''} ${inbound.type} ${inbound.port}`.toLowerCase().includes(query)) return false;
      if (view.status === 'all') return true;
      if (view.status === 'online') return clientConnections(inbound, client).length > 0;
      return clientState(client) === view.status;
    });
    const name = row => String(row.client.name || row.client.username || '');
    const byName = (a, b) => name(a).localeCompare(name(b), undefined, {numeric: true}) || inboundName(a.inbound).localeCompare(inboundName(b.inbound));
    const compare = {
      name: byName,
      usage: (a, b) => used(b.client) - used(a.client) || byName(a, b),
      recent: (a, b) => recentOf(keyOf(b)) - recentOf(keyOf(a)) || byName(a, b),
      expiry: (a, b) => (a.client.expiryTime || Infinity) - (b.client.expiryTime || Infinity) || byName(a, b),
    }[view.sort];
    // Infinity - Infinity is NaN, which falls through to the name.
    return list.sort(compare);
  }

  function fillSelect(id, options, value) {
    const select = $(id), html = options.map(([key, label]) => `<option value="${esc(key)}"${key === value ? ' selected' : ''}>${esc(label)}</option>`).join('');
    if (select.dataset.html === html) return;
    select.dataset.html = html;
    select.innerHTML = html;
    select.value = value;
  }

  function expiryText(client) {
    if (client.expiryTime > 0) return muiDateTime(client.expiryTime);
    if (client.expireAfterDays > 0) return muiT('clients.afterFirstUse', {n: client.expireAfterDays});
    return '∞';
  }

  function rowHTML(row) {
    const {inbound, client} = row, key = esc(keyOf(row)), state = clientState(client), total = Number(client.total || 0), usage = used(client);
    const online = clientConnections(inbound, client).length > 0;
    const color = {ended: 'var(--red)', depleting: 'var(--orange)', disabled: 'var(--muted-2)', active: 'var(--teal)'}[state];
    return `<tr${view.selected.has(keyOf(row)) ? ' class="selected"' : ''}><td><input type="checkbox" data-client-select="${key}"${view.selected.has(keyOf(row)) ? ' checked' : ''} aria-label="${esc(client.name)}"></td>
      <td class="clients-name"><strong>${esc(client.name || client.username || '—')}</strong>${client.notes ? `<span>${esc(client.notes)}</span>` : ''}</td>
      <td data-label="${muiT('clients.colInbound')}"><span>${esc(inboundName(inbound))} <span class="protocol-pill">${esc(inbound.type)}</span></span></td>
      <td data-label="${muiT('table.colStatus')}"><span class="clients-status"><i class="status-dot" style="background:${color}"></i> ${esc(muiT('clients.status.' + state))}${online ? ` <span class="client-online online"><i></i>${esc(muiT('table.online'))}</span>` : ''}${inbound.enabled ? '' : ` <span class="tag">${esc(muiT('clients.inboundOff'))}</span>`}</span></td>
      <td data-label="${muiT('table.colTraffic')}"><span class="traffic-pill${total > 0 && usage >= total ? ' ended' : ''}">${fmt(usage)} / ${total ? fmt(total) : '∞'}</span></td>
      <td data-label="${muiT('clients.colRecent')}">${fmt(recentOf(keyOf(row)))}</td>
      <td data-label="${muiT('clients.colExpiry')}">${esc(expiryText(client))}</td>
      <td class="clients-actions"><div><label class="switch"><input type="checkbox" data-toggle-client="${key}" ${client.enabled ? 'checked' : ''} aria-label="${esc(muiT('common.enable'))}"><span></span></label><button class="inbound-menu-trigger" type="button" data-client-menu="${key}" title="${esc(muiT('table.colMenu'))}">${SF('more')}</button></div></td></tr>`;
  }

  function render() {
    if (!app.state) return;
    $('#clients-search').placeholder = muiT('clients.search');
    fillSelect('#clients-status', STATUSES.map(value => [value, muiT('clients.status.' + value)]), view.status);
    if (view.inbound && !inbounds().some(item => item.id === view.inbound)) view.inbound = '';
    fillSelect('#clients-inbound', [['', muiT('clients.allInbounds')], ...inbounds().filter(item => (item.clients || []).length).map(item => [item.id, inboundName(item)])], view.inbound);
    fillSelect('#clients-sort', SORTS.map(value => [value, muiT('clients.sort.' + value)]), view.sort);
    for (const key of [...view.selected]) if (!find(key)) view.selected.delete(key);

    const list = rows();
    $('#clients-count').textContent = muiT('table.totalRows', {total: list.length});
    renderBulkBar();
    const box = $('#clients-table');
    if (!list.length) {
      box.innerHTML = `<div class="empty">${esc(muiT(allRows().length ? 'clients.noMatch' : 'table.noClientsConfigured'))}</div>`;
      return;
    }
    const size = Number(app.state.state?.settings?.pageSize || 0), pages = size > 0 ? Math.ceil(list.length / size) : 1;
    view.page = Math.min(Math.max(view.page, 1), pages);
    const shown = pages > 1 ? list.slice((view.page - 1) * size, view.page * size) : list;
    const every = list.every(row => view.selected.has(keyOf(row)));
    box.innerHTML = `<label class="clients-select-all"><input type="checkbox" data-client-select-all${every ? ' checked' : ''}> ${esc(muiT('clients.selectAll', {n: list.length}))}</label>
      <table class="clients-table m-cards"><thead><tr><th></th><th>${muiT('mh.colName')}</th><th>${muiT('clients.colInbound')}</th><th>${muiT('table.colStatus')}</th><th>${muiT('table.colTraffic')}</th><th>${muiT('clients.colRecent')}</th><th>${muiT('clients.colExpiry')}</th><th></th></tr></thead><tbody>${shown.map(rowHTML).join('')}</tbody></table>${pages > 1 ? inboundPager(view.page, pages, list.length) : ''}`;
  }

  function renderBulkBar() {
    const bar = $('#clients-bulkbar'), n = view.selected.size;
    bar.hidden = !n;
    const html = n ? `<strong>${esc(muiT('clients.selected', {n}))}</strong>${BULK.map(action => `<button class="small-btn${action === 'delete' ? ' danger-icon' : ''}" type="button" data-bulk="${action}">${SF(ICONS[action])}<span>${esc(muiT('clients.bulk.' + action))}</span></button>`).join('')}<button class="small-btn" type="button" data-bulk="clear">${esc(muiT('clients.clear'))}</button>` : '';
    if (bar.dataset.html === html) return;
    bar.dataset.html = html;
    bar.innerHTML = html;
  }

  async function loadRecent() {
    view.recentAt = Date.now();
    try {
      view.recent = (await api('/api/traffic/history?days=1&usage=1')).usage || {};
      if (app.currentView === 'clients') render();
    } catch { /* the column stays at zero */ }
  }

  async function bulk(action, keys) {
    const body = {action, clients: keys.map(key => ({inboundId: key.split(':')[0], clientId: key.split(':')[1]}))};
    if (action === 'copy') return copyClients(keys);
    if (action === 'extend' || action === 'add-traffic') {
      const answer = await muiPrompt(muiT(action === 'extend' ? 'clients.askDays' : 'clients.askGB', {n: keys.length}), action === 'extend' ? '30' : '100', {title: muiT('clients.bulk.' + action), type: 'number'});
      if (answer === null) return;
      if (action === 'extend') body.days = Math.trunc(Number(answer)) || 0;
      else body.gb = Number(answer) || 0;
    } else if (['delete', 'reset-traffic', 'disable'].includes(action)) {
      if (!await muiConfirm(muiT('clients.confirm.' + action, {n: keys.length}), {title: muiT('clients.bulk.' + action), danger: true})) return;
    }
    report(await api('/api/clients/bulk', {method: 'POST', body: JSON.stringify(body)}));
    await refresh();
    render();
  }

  function report({done, skipped}) {
    if (!skipped.length) { toast(muiT('clients.done', {n: done})); return; }
    muiConfirm(`${muiT('clients.done', {n: done})}\n${muiT('clients.skipped', {n: skipped.length})}\n\n${skipped.map(item => `${item.name}: ${item.reason}`).join('\n')}`, {title: muiT('nav.clients'), confirmText: muiT('common.close'), info: true});
  }

  // copyClients gives the same people access to another inbound. Credentials are
  // new; the name is kept, because one name is one subscription.
  async function copyClients(keys) {
    const targets = inbounds().filter(item => CLIENT_TYPES.includes(item.type) && !singleClientInbound(item.type, item.cipher, item.sudoku));
    if (!targets.length) { toast(muiT('clients.noTarget'), true); return; }
    const target = await chooseInbound(targets, keys.length);
    if (!target) return;
    const names = new Set((target.clients || []).map(client => client.name)), result = {done: 0, skipped: []};
    try {
      for (const key of keys) {
        const source = find(key)?.client;
        if (!source) continue;
        if (names.has(source.name)) { result.skipped.push({name: source.name, reason: muiT('clients.exists')}); continue; }
        const client = {...defaultClient(target.type, target.cipher), name: source.name, username: source.username || source.name};
        for (const field of ['enabled', 'total', 'expiryTime', 'expireAfterDays', 'notes', 'limitIp', 'trafficReset', 'trafficResetDay', 'renewDays', 'renewDay', 'renewWeekday', 'renewMax']) if (source[field] !== undefined) client[field] = source[field];
        await api('/api/clients', {method: 'POST', body: JSON.stringify({inboundId: target.id, client})});
        names.add(source.name);
        result.done++;
      }
    } finally {
      await refresh();
      render();
    }
    report(result);
  }
  const CLIENT_TYPES = ['shadowsocks', 'vmess', 'vless', 'trojan', 'hysteria2', 'tuic', 'anytls', 'mieru', 'sudoku', 'shadowquic', 'trusttunnel', 'naive'];

  function chooseInbound(targets, n) {
    return new Promise(resolve => {
      const box = document.createElement('div');
      box.className = 'modal-backdrop open';
      box.innerHTML = `<section class="modal-panel narrow" role="dialog" aria-modal="true"><header class="modal-titlebar"><span>${esc(muiT('clients.bulk.copy'))}</span></header><div class="modal-content"><p class="twofa-text">${esc(muiT('clients.copyHint', {n}))}</p><div class="field"><label>${esc(muiT('clients.copyTo'))}</label><select>${targets.map(item => `<option value="${esc(item.id)}">${esc(inboundName(item))} · ${esc(item.type)}</option>`).join('')}</select></div></div><footer class="modal-footer"><button type="button" class="outline-btn">${esc(muiT('common.cancel'))}</button><button type="button" class="primary-btn">${esc(muiT('common.copy'))}</button></footer></section>`;
      document.body.appendChild(box);
      const close = value => { box.remove(); resolve(value); };
      $('.outline-btn', box).onclick = () => close(null);
      $('.primary-btn', box).onclick = () => close(targets.find(item => item.id === $('select', box).value));
      $('.primary-btn', box).focus();
    });
  }

  const run = action => Promise.resolve().then(action).catch(error => toast(error.message, true));

  function openMenu(key, trigger) {
    const row = find(key);
    if (!row) return;
    const popover = $('#inbound-popover'), rect = trigger.getBoundingClientRect(), {inbound, client} = row;
    const items = [
      inboundClientLink(inbound, client) && ['qrcode', 'modal.qrTitle', () => openClientQR(key)],
      ['edit', 'action.edit', () => openClientModalFromKey(key)],
      ['area-chart', 'history.title', () => window.MUITraffic.open({inboundId: inbound.id, clientId: client.id}, client.name)],
      ['copy', 'clients.bulk.copy', () => run(() => copyClients([key]))],
      ['reload', 'action.resetTraffic', () => resetClientTraffic(key)],
      !(singleSecretProto(inbound.type, inbound.sudoku) || inbound.type === 'shadowsocks' && inbound.clients.length < 2) && ['delete', 'common.delete', () => deleteClient(key)],
    ].filter(Boolean);
    popover.innerHTML = items.map(([icon, label], index) => `<button type="button" data-item="${index}"${icon === 'delete' ? ' class="danger"' : ''}>${SF(icon)}<span>${esc(muiT(label))}</span></button>`).join('');
    popover.classList.add('open');
    popover.style.left = `${Math.max(12, Math.min(rect.right - 252, window.innerWidth - 266))}px`;
    popover.style.top = `${Math.max(12, Math.min(rect.bottom + 6, window.innerHeight - popover.offsetHeight - 12))}px`;
    $$('[data-item]', popover).forEach(button => { button.onclick = () => { closeInboundPopover(); items[Number(button.dataset.item)][2](); }; });
  }

  $('#clients-search').addEventListener('input', event => { view.query = event.target.value; view.page = 1; render(); });
  for (const name of ['status', 'inbound', 'sort']) $('#clients-' + name).addEventListener('change', event => { view[name] = event.target.value; view.page = 1; render(); });
  root.addEventListener('change', event => {
    const box = event.target;
    if (box.dataset.clientSelect) view.selected[box.checked ? 'add' : 'delete'](box.dataset.clientSelect);
    else if ('clientSelectAll' in box.dataset) for (const row of rows()) view.selected[box.checked ? 'add' : 'delete'](keyOf(row));
    else if (box.dataset.toggleClient) { toggleClient(box.dataset.toggleClient, box.checked); return; }
    else return;
    render();
  });
  root.addEventListener('click', event => {
    const menu = event.target.closest('[data-client-menu]'), action = event.target.closest('[data-bulk]')?.dataset.bulk, page = event.target.closest('[data-page]');
    if (menu) openMenu(menu.dataset.clientMenu, menu);
    else if (action === 'clear') { view.selected.clear(); render(); }
    else if (action) run(() => bulk(action, [...view.selected]));
    else if (page && !page.disabled) { view.page = Number(page.dataset.page); render(); }
  });

  window.MUIClients = {
    open() { render(); loadRecent(); },
    // Called after each refresh of the state.
    render() {
      if (app.currentView !== 'clients') return;
      render();
      if (Date.now() - view.recentAt > 60000) loadRecent();
    },
  };
})();
