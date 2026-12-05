// Briefs page: ask agents for work and follow it.
(function () {
  'use strict';
  const { $, api, el, alertBox, fmtTime } = window.antro;
  const list = $('#briefs-list'), form = $('#brief-form'), msg = $('#brief-msg');
  const labels = { open: 'Open', claimed: 'Claimed', drafted: 'Draft ready', done: 'Done', dropped: 'Dropped' };
  let brands = {};

  async function load() {
    try {
      const r = await api('GET', '/briefs?all=1');
      const order = ['drafted', 'claimed', 'open', 'done', 'dropped'];
      const rows = r.briefs.sort((a, b) => order.indexOf(a.state) - order.indexOf(b.state));
      list.replaceChildren(...(rows.length ? rows.map(card) : [el('div.card.empty', el('p.muted', 'No briefs yet.'))]));
    } catch (e) { alertBox(e.message); }
  }

  function card(b) {
    const act = (label, state, cls) => el('button.btn.small' + (cls || ''), { onclick: () => set(b.id, state) }, label);
    return el('div.card', el('div.row.between',
      el('div', el('h2', b.title),
        el('div.small.muted', [labels[b.state], b.claimed_by && 'by ' + b.claimed_by, b.kind, brands[b.brand_id], b.due_at && 'due ' + fmtTime(b.due_at)].filter(Boolean).join(' · '))),
      el('div.row',
        b.item_id ? el('a.btn.small.primary', { href: '/content/' + b.item_id }, 'Open draft') : null,
        b.state === 'done' || b.state === 'dropped' ? act('Reopen', 'open') : [act('Done', 'done'), act('Drop', 'dropped', '.ghost')])),
      b.notes ? el('p.small.pre-wrap', b.notes) : null);
  }

  async function set(id, state) {
    try { await api('PATCH', '/briefs/' + id, { state }); load(); } catch (e) { alertBox(e.message); }
  }

  form.addEventListener('submit', async e => {
    e.preventDefault();
    const f = Object.fromEntries(new FormData(form));
    if (!f.due_at) delete f.due_at;
    msg.textContent = '';
    try { await api('POST', '/briefs', f); form.reset(); load(); } catch (err) { msg.className = 'form-msg small err'; msg.textContent = err.message; }
  });

  (async () => {
    try {
      const r = await api('GET', '/brands');
      for (const b of r.brands) { brands[b.ID] = b.Name; $('#brief-brand').append(el('option', { value: b.ID }, b.Name)); }
    } catch (_) { }
    load();
    setInterval(load, 15000);
  })();
})();
