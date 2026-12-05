// Approvals page: posts agents submitted, with veto countdowns.
(function () {
  'use strict';
  const { $, api, el, alertBox, fmtTime, until } = window.antro;
  const list = $('#approvals-list'), dlg = $('#veto-dialog');
  let rows = [], now = new Date(), paused = false, vetoId = null;

  async function load() {
    try {
      const r = await api('GET', '/approvals');
      rows = r.approvals; now = new Date(r.now); paused = r.paused;
      render();
    } catch (e) { alertBox(e.message); }
  }

  function countdown(p) {
    if (p.state === 'veto_window' && p.auto_approve_at) {
      return paused ? 'Timer stopped while agents are paused' : 'Approves itself in ' + until(p.auto_approve_at, now) + ' (' + fmtTime(p.auto_approve_at) + ') unless you veto it';
    }
    return 'Waiting for you. Nothing is released until you approve.';
  }

  function card(row) {
    const p = row.post;
    const probs = (p.problems || []).filter(x => x.blocking);
    return el('div.card.approval', { dataset: { id: p.id } },
      el('div.row.between',
        el('div', el('h2', row.item_title || '(untitled)'),
          el('div.small.muted', p.platform_name + ' · ' + p.account_name + ' · ', el('span.badge.agent', p.submitted_by || p.created_by),
            p.release_at ? ' · releases ' + fmtTime(p.release_at) : ' · releases when approved')),
        row.thumb ? el('img.preview', { src: row.thumb, alt: '' }) : null),
      p.title ? el('p', el('b', 'Title for this account: '), p.title) : null,
      row.item_description ? el('p.small.muted', row.item_description.slice(0, 300)) : null,
      p.rationale ? el('p', el('b', 'Why: '), p.rationale) : null,
      p.plan ? el('p.small.muted', p.plan) : null,
      probs.length ? el('div.problems', probs.map(x => el('p.err', x.message))) : null,
      el('p.' + (p.state === 'veto_window' ? 'ok-text' : 'muted') + '.small', countdown(p)),
      el('div.row',
        el('button.btn.primary', { disabled: probs.length > 0, title: probs.length ? 'Fix the problems first (Edit)' : '', onclick: () => approve(p.id) }, p.state === 'veto_window' ? 'Approve now' : 'Approve'),
        el('a.btn', { href: '/content/' + p.item_id }, 'Edit'),
        el('button.btn.ghost.danger', { onclick: () => { vetoId = p.id; $('#veto-note').value = ''; dlg.showModal(); } }, 'Veto')));
  }

  function render() {
    if (!rows.length) { list.replaceChildren(el('div.card.empty', el('p', el('b', 'Nothing waiting for you.')), el('p.muted', 'Posts agents submit appear here, or go to a veto window if the account\'s rule is "Auto unless I veto".'))); return; }
    list.replaceChildren(...rows.map(card));
  }

  async function approve(id) {
    try { await api('POST', '/posts/' + id + '/approve'); await load(); window.antro.refreshBar(); } catch (e) { alertBox(e.message); }
  }

  $('#veto-ok').addEventListener('click', async e => {
    e.preventDefault();
    const note = $('#veto-note').value.trim();
    dlg.close();
    try { await api('POST', '/posts/' + vetoId + '/veto', { note }); await load(); window.antro.refreshBar(); } catch (err) { alertBox(err.message); }
  });
  $('#veto-cancel').addEventListener('click', e => { e.preventDefault(); dlg.close(); });
  load();
  setInterval(load, 20000);
  setInterval(() => { now = new Date(now.getTime() + 30000); render(); }, 30000);
})();
