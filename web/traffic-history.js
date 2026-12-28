/* 流量历史：仪表盘卡片和客户端 / 入站的历史窗口。数据来自 traffic_history.go。 */
(() => {
  'use strict';
  const RANGES = [1, 7, 30, 90];
  const SVG = 'http://www.w3.org/2000/svg';

  const rangeLabel = days => days === 1 ? muiT('history.hours', {n: 24}) : muiT('history.days', {n: days});
  // The dates are days in the time zone of the panel, so they are not converted.
  const dayLabel = (date, options = {month: 'numeric', day: 'numeric'}) => new Intl.DateTimeFormat(muiLocale(), {...options, timeZone: 'UTC'}).format(new Date(date + 'T00:00:00Z'));
  const pointLabel = point => point.hour < 0 ? dayLabel(point.date, {year: 'numeric', month: 'numeric', day: 'numeric'}) : `${dayLabel(point.date)} ${String(point.hour).padStart(2, '0')}:00`;

  // niceTicks returns round values in the unit fmt() shows, 1024 to the next.
  function niceTicks(max) {
    if (max <= 0) return [0];
    const unit = 1024 ** Math.min(4, Math.floor(Math.log(max) / Math.log(1024))), raw = max / unit / 4;
    const base = 10 ** Math.floor(Math.log10(raw)), step = [1, 2, 2.5, 5, 10].map(n => n * base).find(n => n >= raw) * unit;
    return Array.from({length: Math.ceil(max / step) + 1}, (_, index) => index * step);
  }

  const topRounded = (x, y, width, height, radius) => {
    const r = Math.min(radius, width / 2, height);
    return `M${x} ${y + height}V${y + r}Q${x} ${y} ${x + r} ${y}H${x + width - r}Q${x + width} ${y} ${x + width} ${y + r}V${y + height}Z`;
  };

  function draw(box, points) {
    const width = Math.max(260, box.clientWidth), height = 210, left = 58, right = 8, top = 10, bottom = 26;
    const ticks = niceTicks(Math.max(...points.map(point => point.up + point.down))), max = ticks[ticks.length - 1] || 1;
    const plotW = width - left - right, plotH = height - top - bottom, base = top + plotH;
    const slot = plotW / points.length, bar = Math.min(24, Math.max(1.5, slot - Math.max(2, slot * .25)));
    const y = value => plotH * value / max;
    const every = Math.ceil(points.length / Math.max(2, Math.floor(plotW / 62)));
    let html = ticks.map(tick => `<line class="th-grid" x1="${left}" x2="${width - right}" y1="${base - y(tick)}" y2="${base - y(tick)}"/><text class="th-label" x="${left - 8}" y="${base - y(tick) + 4}" text-anchor="end">${esc(fmt(tick))}</text>`).join('');
    points.forEach((point, index) => {
      const x = left + slot * index + (slot - bar) / 2, down = y(point.down), up = y(point.up), gap = down > 2 && up > 3 ? 2 : 0;
      if (down > 0) html += up > 0 ? `<rect class="th-down" x="${x}" y="${base - down}" width="${bar}" height="${down}"/>` : `<path class="th-down" d="${topRounded(x, base - down, bar, down, 4)}"/>`;
      if (up > 0) html += `<path class="th-up" d="${topRounded(x, base - down - up, bar, up - gap, 4)}"/>`;
      if (index % every === 0) html += `<text class="th-label" x="${left + slot * (index + .5)}" y="${height - 7}" text-anchor="middle">${esc(point.hour < 0 ? dayLabel(point.date) : String(point.hour).padStart(2, '0') + ':00')}</text>`;
    });
    html += `<rect class="th-cursor" y="${top}" width="${slot}" height="${plotH}" hidden/>`;
    const svg = $('svg', box);
    svg.setAttribute('viewBox', `0 0 ${width} ${height}`);
    svg.setAttribute('width', width);
    svg.setAttribute('height', height);
    svg.innerHTML = html;

    const tip = $('.th-tip', box), cursor = $('.th-cursor', svg);
    const show = index => {
      box.active = index;
      const point = points[index];
      tip.hidden = !point;
      if (!point) { cursor.setAttribute('hidden', ''); return; }
      cursor.removeAttribute('hidden');
      cursor.setAttribute('x', left + slot * index);
      tip.innerHTML = `<strong>${esc(pointLabel(point))}</strong><span><i class="th-key down"></i>${esc(muiT('history.down'))}<b>${fmt(point.down)}</b></span><span><i class="th-key up"></i>${esc(muiT('history.up'))}<b>${fmt(point.up)}</b></span>`;
      tip.style.left = `${Math.max(0, Math.min(left + slot * (index + .5) - tip.offsetWidth / 2, width - tip.offsetWidth))}px`;
    };
    svg.onpointermove = svg.onpointerdown = event => {
      const index = Math.floor((event.clientX - svg.getBoundingClientRect().left - left) / slot);
      show(index >= 0 && index < points.length ? index : -1);
    };
    svg.onpointerleave = event => { if (event.pointerType === 'mouse') show(-1); };
    svg.onblur = () => show(-1);
    svg.onkeydown = event => {
      const step = {ArrowLeft: -1, ArrowRight: 1}[event.key];
      if (!step) return;
      event.preventDefault();
      show(Math.min(points.length - 1, Math.max(0, (box.active >= 0 ? box.active : step > 0 ? -1 : points.length) + step)));
    };
    show(box.active >= 0 && box.active < points.length ? box.active : -1);
  }

  /* panel fills an element with range buttons, totals, chart and table. */
  function panel(root, query, extra) {
    root.innerHTML = `<div class="th-head"><div class="segmented th-ranges">${RANGES.map(days => `<button type="button" data-days="${days}"></button>`).join('')}</div><div class="th-legend"></div></div>
      <div class="th-chart" dir="ltr"><svg xmlns="${SVG}" role="img" tabindex="0"></svg><div class="th-tip" hidden></div></div><p class="th-note"></p>${extra ? '<div class="th-extra"></div>' : ''}<details class="th-data"><summary></summary><div></div></details>`;
    const chart = $('.th-chart', root), self = {days: 1, data: null};
    const render = () => {
      $$('[data-days]', root).forEach(button => { button.textContent = rangeLabel(Number(button.dataset.days)); button.classList.toggle('active', Number(button.dataset.days) === self.days); });
      syncSegmentedEdges($('.th-ranges', root));
      $('.th-data summary', root).textContent = muiT('history.table');
      $('svg', chart).setAttribute('aria-label', muiT('history.title'));
      const data = self.data;
      if (!data) return;
      $('.th-legend', root).innerHTML = `<span><i class="th-key down"></i>${esc(muiT('history.down'))} <b>${fmt(data.down)}</b></span><span><i class="th-key up"></i>${esc(muiT('history.up'))} <b>${fmt(data.up)}</b></span>`;
      const empty = !(data.up + data.down);
      $('.th-note', root).textContent = empty ? muiT('history.empty') : '';
      chart.hidden = $('.th-data', root).hidden = empty;
      if (!empty && chart.clientWidth) draw(chart, data.points);
      $('.th-data > div', root).innerHTML = `<table><thead><tr><th>${esc(muiT('history.time'))}</th><th>${esc(muiT('history.down'))}</th><th>${esc(muiT('history.up'))}</th></tr></thead><tbody>${data.points.filter(point => point.up + point.down).reverse().map(point => `<tr><td>${esc(pointLabel(point))}</td><td>${fmt(point.down)}</td><td>${fmt(point.up)}</td></tr>`).join('')}</tbody></table>`;
      if (extra) $('.th-extra', root).innerHTML = empty ? '' : extra(data);
    };
    const load = async () => {
      const days = self.days;
      try {
        const data = await api(`/api/traffic/history?${new URLSearchParams({...query, days})}`);
        if (days !== self.days) return; // another range was chosen meanwhile
        self.data = data;
        render();
      } catch (error) { toast(error.message, true); }
    };
    $('.th-ranges', root).onclick = event => {
      const days = Number(event.target.closest('[data-days]')?.dataset.days);
      if (!days || days === self.days) return;
      self.days = days;
      chart.active = -1;
      render();
      load();
    };
    let width = 0;
    new ResizeObserver(() => { if (chart.clientWidth && chart.clientWidth !== width) { width = chart.clientWidth; render(); } }).observe(root);
    render();
    return {render, load};
  }

  function topClients(data) {
    const names = new Map((app.state?.state?.inbounds || []).flatMap(inbound => (inbound.clients || []).map(client => [`${inbound.id}:${client.id}`, `${client.name || client.username} · ${inbound.notes || inbound.name}`])));
    const top = Object.entries(data.usage || {}).filter(([key]) => names.has(key)).map(([key, [up, down]]) => [key, up + down]).filter(([, sum]) => sum > 0).sort((a, b) => b[1] - a[1]).slice(0, 5);
    if (!top.length) return '';
    return `<h3>${esc(muiT('history.top'))}</h3><ol class="th-top">${top.map(([key, sum]) => `<li><button type="button" data-history-client="${esc(key)}"><span>${esc(names.get(key))}</span><b>${fmt(sum)}</b><i style="width:${Math.max(1, sum / top[0][1] * 100)}%"></i></button></li>`).join('')}</ol>`;
  }

  const layout = $('#view-dashboard .dashboard-layout');
  const card = document.createElement('article');
  card.className = 'overview-card th-card';
  card.innerHTML = '<header class="overview-card-header"><span data-i18n="history.title"></span></header><div class="th-body"></div>';
  layout.appendChild(card);
  const dashboard = panel($('.th-body', card), {usage: 1}, topClients);
  let loadedAt = 0, dialog = null;
  card.addEventListener('click', event => {
    const key = event.target.closest('[data-history-client]')?.dataset.historyClient;
    if (!key) return;
    const [inboundId, clientId] = key.split(':');
    open({inboundId, clientId}, $('span', event.target.closest('button')).textContent);
  });

  function open(query, title) {
    const box = document.createElement('div');
    box.className = 'modal-backdrop open';
    box.innerHTML = `<section class="modal-panel cpu-history-panel" role="dialog" aria-modal="true"><header class="modal-titlebar"><span></span><button class="modal-close" type="button" aria-label="${esc(muiT('common.close'))}">${SF('close')}</button></header><div class="modal-content th-body"></div></section>`;
    $('.modal-titlebar span', box).textContent = `${muiT('history.title')} · ${title}`;
    document.body.appendChild(box);
    const onKey = event => { if (event.key === 'Escape') close(); };
    const close = () => { box.remove(); dialog = null; document.removeEventListener('keydown', onKey); };
    document.addEventListener('keydown', onKey);
    $('.modal-close', box).onclick = close;
    box.addEventListener('mousedown', event => { if (event.target === box) close(); });
    dialog = panel($('.th-body', box), query);
    dialog.load();
    $('.modal-close', box).focus({preventScroll: true});
  }

  window.MUITraffic = {
    open,
    render() { $('[data-i18n]', card).textContent = muiT('history.title'); dashboard.render(); dialog?.render(); },
    // Called after each refresh of the state; the history itself changes slowly.
    refresh() {
      if (app.currentView !== 'dashboard' || Date.now() - loadedAt < 60000) return;
      loadedAt = Date.now();
      dashboard.load();
    },
  };
  window.MUITraffic.render();
})();
