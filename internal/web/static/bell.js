// The notification bell in the top bar: unread count, list, mark read, dismiss.
(function () {
  'use strict';
  const { $, api, el } = window.antro;
  const bell = $('#bell'), pop = $('#bell-pop'), count = $('#bell-count');
  if (!bell) return;

  let open = false;
  const when = t => window.antro.fmtTime ? window.antro.fmtTime(t) : new Date(t).toLocaleString();

  async function load() {
    try {
      const d = await api('GET', '/notices');
      count.textContent = d.unread > 9 ? '9+' : String(d.unread);
      count.classList.toggle('hidden', !d.unread);
      if (open) draw(d.notices);
      return d;
    } catch (e) { /* antro restarting: try again next tick */ }
  }

  function draw(list) {
    const head = el('div.head', el('b', 'Notifications'),
      el('button.link', { type: 'button', onclick: async () => { await api('POST', '/notices/read', {}); load(); } }, 'Mark all read'),
      el('button.link', { type: 'button', onclick: async () => { await api('POST', '/notices/dismiss', {}); load(); } }, 'Clear all'));
    const rows = list.length ? list.map(n => el('div.notice-row' + (n.read ? '' : '.unread'), {
      onclick: async () => { await api('POST', '/notices/read', { id: n.id }); if (n.path) location.href = n.path; else load(); },
    }, el('div', el('div.t', n.title), n.body ? el('div.b', n.body) : null, el('div.small.muted', when(n.at))),
      el('button.x', { type: 'button', title: 'Dismiss', onclick: async ev => { ev.stopPropagation(); await api('POST', '/notices/dismiss', { id: n.id }); load(); } }, '×')))
      : [el('p.muted.pad', 'All caught up.')];
    pop.replaceChildren(head, ...rows);
  }

  bell.addEventListener('click', async ev => {
    ev.stopPropagation();
    open = !open;
    pop.classList.toggle('hidden', !open);
    if (open) { const d = await load(); if (d) draw(d.notices); }
  });
  document.addEventListener('click', ev => { if (open && !pop.contains(ev.target)) { open = false; pop.classList.add('hidden'); } });
  load();
  setInterval(load, 20000);
})();
