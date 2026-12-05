// Analytics: totals, followers and daily views charts, per-platform table,
// top posts, and typed-in follower counts for X and TikTok.
(function () {
  'use strict';
  const { $, $$, api, el, alertBox } = window.antro;
  const NS = 'http://www.w3.org/2000/svg';
  const nf = new Intl.NumberFormat('en-GB', { notation: 'compact', maximumFractionDigits: 1 });
  const full = new Intl.NumberFormat('en-GB');
  const num = n => n >= 10000 ? nf.format(n) : full.format(Math.round(n));
  const delta = n => n === 0 ? '–' : (n > 0 ? '+' : '−') + full.format(Math.abs(Math.round(n)));
  const dayLabel = t => new Date(t).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', timeZone: 'UTC' });
  const state = { scope: '', days: 28 };
  let brands = [], accounts = [];

  const platformName = p => ({ youtube: 'YouTube', instagram: 'Instagram', facebook: 'Facebook', x: 'X', tiktok: 'TikTok' })[p] || p;

  function svg(tag, attrs, ...kids) {
    const n = document.createElementNS(NS, tag);
    for (const [k, v] of Object.entries(attrs || {})) n.setAttribute(k, v);
    kids.forEach(k => n.append(k));
    return n;
  }

  // chart draws a line (or bars) with a min/max label and a tooltip per point.
  function chart(box, pts, { bars = false, empty }) {
    if (!pts || !pts.length) { box.replaceChildren(el('p.muted.small', empty)); return; }
    const W = 520, H = 160, L = 44, B = 22, T = 8, R = 8;
    const vals = pts.map(p => p.value);
    let min = bars ? 0 : Math.min(...vals), max = Math.max(...vals);
    if (max === min) { max = min + 1; if (!bars) min = Math.max(0, min - 1); }
    const x = i => L + (pts.length === 1 ? (W - L - R) / 2 : i * (W - L - R) / (pts.length - 1));
    const y = v => T + (H - T - B) * (1 - (v - min) / (max - min));
    const g = svg('svg', { viewBox: `0 0 ${W} ${H}`, class: 'chart', role: 'img' });
    [min, (min + max) / 2, max].forEach(v => {
      g.append(svg('line', { x1: L, x2: W - R, y1: y(v), y2: y(v), class: 'grid-line' }));
      const t = svg('text', { x: L - 6, y: y(v) + 4, class: 'axis', 'text-anchor': 'end' }); t.textContent = num(v); g.append(t);
    });
    [0, pts.length - 1].forEach((i, k) => {
      if (k && pts.length === 1) return;
      const t = svg('text', { x: x(i), y: H - 6, class: 'axis', 'text-anchor': i === 0 ? 'start' : 'end' }); t.textContent = dayLabel(pts[i].at); g.append(t);
    });
    if (bars) {
      const w = Math.max(1, Math.min(14, (W - L - R) / pts.length - 1));
      pts.forEach((p, i) => { const r = svg('rect', { x: x(i) - w / 2, y: y(p.value), width: w, height: Math.max(0, y(min) - y(p.value)), class: 'bar-pt' }); const t = svg('title'); t.textContent = dayLabel(p.at) + ': ' + full.format(Math.round(p.value)); r.append(t); g.append(r); });
    } else {
      g.append(svg('polyline', { points: pts.map((p, i) => x(i) + ',' + y(p.value)).join(' '), class: 'line-pt', fill: 'none' }));
      pts.forEach((p, i) => { const c = svg('circle', { cx: x(i), cy: y(p.value), r: pts.length > 40 ? 2 : 3.5, class: 'dot-pt' }); const t = svg('title'); t.textContent = dayLabel(p.at) + ': ' + full.format(Math.round(p.value)); c.append(t); g.append(c); });
    }
    box.replaceChildren(g);
  }

  const card = (label, value, sub) => el('div.card.stat', el('div.small.muted', label), el('div.big', value), sub ? el('div.small.muted', sub) : '');
  const acctName = a => platformName(a.platform) + ' ' + (a.handle || '');

  function render(r) {
    $('#an-cards').replaceChildren(
      card('Followers', num(r.followers), delta(r.followers_change) + ' in ' + r.days + ' days'),
      card('Views', num(r.views), 'see the note below the chart'),
      card('Posts published', String(r.posts_in_period), 'in the last ' + r.days + ' days'));
    chart($('#an-followers'), r.followers_series, { empty: 'No follower counts yet. Connected accounts are read every 6 hours; for X and TikTok type a count in the Accounts table below.' });
    chart($('#an-views'), r.views_series, { bars: true, empty: 'No daily view history yet. YouTube provides it; refresh once YouTube is connected.' });
    $('#an-views-note').textContent = r.views_series && r.views_series.length ? 'Channels that report a daily history (YouTube). Other platforms are in the tables.' : '';

    $('#an-platforms').replaceChildren(...(r.platforms.length ? r.platforms.map(p => el('tr',
      el('td', platformName(p.platform)), el('td', String(p.accounts)), el('td', num(p.followers)), el('td', delta(p.followers_change)),
      el('td', num(p.views)), el('td', num(p.likes)), el('td', num(p.comments)), el('td', String(p.posts_in_period))))
      : [el('tr', el('td.muted', { colSpan: 8 }, 'No accounts in this scope.'))]));

    $('#an-top').replaceChildren(...(r.top_posts.length ? r.top_posts.map(p => el('tr',
      el('td', p.link ? el('a', { href: p.link, target: '_blank', rel: 'noopener' }, p.title || '(untitled)') : (p.title || '(untitled)'), p.manual ? el('span.badge', 'typed in') : ''),
      el('td.small', acctName(p)), el('td.small.muted', dayLabel(p.published_at)),
      el('td', num(p.views)), el('td', num(p.likes)), el('td', num(p.comments))))
      : [el('tr', el('td.muted', { colSpan: 6 }, 'No posts published in this period yet.'))]));

    const viewsNote = a => a.views_kind === 'period' ? num(a.views) : a.views_kind === 'posts_to_date' ? num(a.views) + ' to date' : '–';
    $('#an-accounts').replaceChildren(...(r.accounts.length ? r.accounts.map(a => {
      const cells = [el('td', acctName(a)), el('td', a.has_followers ? num(a.followers) : '–'), el('td', a.has_followers ? delta(a.followers_change) : '–'),
        el('td', viewsNote(a)), el('td', num(a.likes)), el('td', num(a.comments))];
      if (a.manual) {
        const input = el('input', { type: 'number', min: '0', step: '1', placeholder: 'followers now', 'aria-label': 'Followers of ' + acctName(a) });
        const btn = el('button.btn.small', { type: 'button', onclick: async () => {
          if (input.value === '') return;
          try { btn.disabled = true; await api('POST', '/accounts/' + a.account_id + '/stats', { followers: Number(input.value) }); await load(); }
          catch (e) { alertBox(e.message); btn.disabled = false; }
        } }, 'Save');
        cells.push(el('td.an-manual', input, btn));
      } else cells.push(el('td.small.muted', 'from ' + platformName(a.platform)));
      return el('tr', ...cells);
    }) : [el('tr', el('td.muted', { colSpan: 7 }, 'No accounts yet. Add one on the Accounts page.'))]));
  }

  async function load() {
    const q = new URLSearchParams({ days: state.days });
    if (state.scope.startsWith('b:')) q.set('brand', state.scope.slice(2));
    if (state.scope.startsWith('a:')) q.set('account', state.scope.slice(2));
    try { render(await api('GET', '/analytics?' + q)); } catch (e) { alertBox(e.message); }
  }

  async function init() {
    try {
      const [b, a] = await Promise.all([api('GET', '/brands'), api('GET', '/accounts')]);
      brands = b.brands || []; accounts = a.accounts || [];
      const sel = $('#an-scope');
      brands.forEach(br => {
        sel.append(el('option', { value: 'b:' + br.ID }, br.Name));
        accounts.filter(x => x.BrandID === br.ID).forEach(x => sel.append(el('option', { value: 'a:' + x.ID }, '    ' + platformName(x.Platform) + ' ' + (x.Handle || x.DisplayName))));
      });
      sel.addEventListener('change', () => { state.scope = sel.value; load(); });
    } catch (e) { alertBox(e.message); }
    $$('#an-days a').forEach(a => a.addEventListener('click', e => {
      e.preventDefault();
      $$('#an-days a').forEach(x => x.classList.toggle('on', x === a));
      state.days = Number(a.dataset.d); load();
    }));
    $('#an-sync').addEventListener('click', async e => {
      const btn = e.currentTarget; btn.disabled = true; btn.textContent = 'Refreshing…';
      try { await api('POST', '/analytics/sync'); await load(); }
      catch (err) { alertBox(err.message); }
      btn.disabled = false; btn.textContent = 'Refresh from platforms';
    });
    load();
  }
  init();
})();
