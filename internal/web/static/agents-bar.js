// On every page: the agent pill and Pause button in the top bar, and the
// Approvals badge in the sidebar. On Home it fills the "Waiting for you" card.
(function () {
  'use strict';
  const { $, api, el } = window.antro;
  const zone = document.body.dataset.zone || undefined;

  const fmtTime = t => t ? new Date(t).toLocaleString('en-GB', { timeZone: zone, weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }) : '';
  function until(t, now) {
    const ms = new Date(t) - now;
    if (ms <= 0) return 'any moment now';
    const m = Math.round(ms / 60000), h = Math.floor(m / 60);
    return h ? h + ' h ' + (m % 60) + ' min' : m + ' min';
  }
  window.antro.fmtTime = fmtTime;
  window.antro.until = until;

  const pill = $('#agent-pill'), pauseBtn = $('#agent-pause');
  let paused = false;

  async function refresh() {
    try {
      const [ov, ag] = await Promise.all([api('GET', '/overview'), api('GET', '/agents')]);
      paused = !!ov.paused;
      const n = ag.agents.length, working = ag.agents.filter(a => a.status === 'working').length;
      if (pill) {
        pill.replaceChildren(el('i.dot' + (paused ? '.err' : n ? '.ok' : '.idle')),
          paused ? 'Agents paused' : n === 0 ? 'No agents yet' : working ? working + ' of ' + n + ' agents working' : n + (n === 1 ? ' agent' : ' agents') + ' idle');
      }
      if (pauseBtn) { pauseBtn.textContent = paused ? 'Resume agents' : 'Pause agents'; pauseBtn.classList.toggle('danger', !paused); }
      const waiting = (ov.awaiting_approval || 0) + (ov.in_veto_window || 0);
      const link = $('.nav a[href="/approvals"]');
      if (link) {
        let b = $('.ms', link) || link.appendChild(el('span.ms'));
        b.textContent = waiting ? String(waiting) : '';
        b.hidden = !waiting;
      }
      const mlink = $('.nav a[href="/manual"]');
      if (mlink) {
        const b = $('.ms', mlink) || mlink.appendChild(el('span.ms'));
        const n = ov.manual_waiting || 0;
        b.textContent = n ? String(n) : '';
        b.hidden = !n;
      }
      const home = $('#home-waiting');
      if (home) renderHome(home, ov, ag);
    } catch (_) { /* antro is restarting; try again */ }
  }

  function renderHome(box, ov, ag) {
    const waiting = ov.awaiting_approval || 0, windowed = ov.in_veto_window || 0;
    const kids = [];
    if (waiting + windowed === 0) kids.push(el('p.muted', 'Nothing is waiting for you.'));
    else {
      if (waiting) kids.push(el('p', el('b', waiting + (waiting === 1 ? ' post waits' : ' posts wait')), ' for your approval.'));
      if (windowed) kids.push(el('p', el('b', windowed + (windowed === 1 ? ' post is' : ' posts are')), ' in a veto window and will release by themselves unless you veto them.'));
      kids.push(el('a.btn.primary.small', { href: '/approvals' }, 'Review'));
    }
    if (ov.manual_due) kids.push(el('p', el('b', ov.manual_due + (ov.manual_due === 1 ? ' post is' : ' posts are')), ' ready for you to post by hand. ', el('a', { href: '/manual' }, 'Open the Manual queue')));
    if (ov.failed) kids.push(el('p.err', ov.failed + (ov.failed === 1 ? ' post failed' : ' posts failed') + '. ', el('a', { href: '/content' }, 'See Content')));
    if (ag.agents.length === 0) kids.push(el('p.muted.small', 'No agents are set up. Add one on the ', el('a', { href: '/agents' }, 'Agents'), ' page.'));
    box.replaceChildren(...kids);
  }

  if (pauseBtn) pauseBtn.addEventListener('click', async () => {
    pauseBtn.disabled = true;
    try { await api('PUT', '/guardrails', { paused: !paused }); } finally { pauseBtn.disabled = false; }
    refresh();
  });
  refresh();
  setInterval(refresh, 15000);
  window.antro.refreshBar = refresh;
})();
