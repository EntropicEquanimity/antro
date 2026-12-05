// Activity page: what agents, rules and you have done.
(function () {
  'use strict';
  const { $, $$, api, el, alertBox, fmtTime } = window.antro;
  const body = $('#activity-rows');
  let filter = 'all';
  const who = a => a === 'person' ? 'You' : a === 'rule' ? 'A release rule' : a === 'system' ? 'antro' : a;

  async function load() {
    try {
      const r = await api('GET', '/activity?limit=200' + (filter === 'all' ? '' : '&actor=' + encodeURIComponent(filter)));
      body.replaceChildren(...(r.activity.length ? r.activity.map(a =>
        el('tr', el('td.small.muted', fmtTime(a.at)), el('td', a.actor.startsWith('agent:') ? el('span.badge.agent', a.actor) : who(a.actor)), el('td', a.message || a.verb)))
        : [el('tr', el('td.muted', { colSpan: 3 }, 'Nothing yet.'))]));
    } catch (e) { alertBox(e.message); }
  }
  $$('.tabs a').forEach(a => a.addEventListener('click', e => {
    e.preventDefault();
    $$('.tabs a').forEach(x => x.classList.toggle('on', x === a));
    filter = a.dataset.f; load();
  }));
  load();
  setInterval(load, 10000);
})();
