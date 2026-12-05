// Agents page: agents and tokens, release rules, guardrails.
(function () {
  'use strict';
  const { $, api, el, alertBox, fmtTime } = window.antro;
  const modes = [['ask', 'Ask me'], ['auto', 'Auto unless I veto'], ['off', 'Agents off']];

  // ---- agents
  async function loadAgents() {
    const r = await api('GET', '/agents');
    const box = $('#agents-list');
    if (!r.agents.length) { box.replaceChildren(el('p.muted', 'No agents yet. Add one, then give its token to the agent (for Claude Code: in its MCP settings).')); return; }
    box.replaceChildren(el('table.content-table', el('thead', el('tr', ...['Agent', 'Status', 'Last seen', 'Token', ''].map(h => el('th', h)))),
      el('tbody', r.agents.map(a => el('tr',
        el('td', el('b', a.id), a.role ? el('div.small.muted', a.role) : null),
        el('td', a.status === 'working' ? el('span.ok-text', 'Working: ' + a.current_task) : 'Idle'),
        el('td.small', a.last_seen_at ? fmtTime(a.last_seen_at) : el('span.muted', 'Never')),
        el('td.small', a.active_tokens ? 'Active' : el('span.err', 'Revoked')),
        el('td', el('div.row', el('button.btn.small', { onclick: () => rotate(a.id) }, 'New token'),
          a.active_tokens ? el('button.btn.small.ghost', { onclick: () => revoke(a.id) }, 'Revoke') : null,
          el('button.btn.small.ghost.danger', { onclick: () => remove(a.id) }, 'Delete'))))))));
  }
  function showToken(name, token) {
    $('#token-name').textContent = name;
    $('#token-value').textContent = token;
    $('#token-config').textContent = JSON.stringify({ mcpServers: { antro: { command: 'antro', args: ['mcp'], env: { ANTRO_TOKEN: token, ANTRO_URL: location.origin } } } }, null, 2);
    $('#token-dialog').showModal();
  }
  async function rotate(id) {
    if (!confirm('Issue a new token for ' + id + '? Its current token stops working.')) return;
    try { const r = await api('POST', '/agents/' + id + '/token'); showToken(id, r.token); loadAgents(); } catch (e) { alertBox(e.message); }
  }
  async function revoke(id) {
    if (!confirm('Revoke the token of ' + id + '? The agent is locked out until you issue a new one.')) return;
    try { await api('POST', '/agents/' + id + '/revoke'); loadAgents(); window.antro.refreshBar(); } catch (e) { alertBox(e.message); }
  }
  async function remove(id) {
    if (!confirm('Delete agent ' + id + '? Its posts and history stay.')) return;
    try { await api('DELETE', '/agents/' + id); loadAgents(); window.antro.refreshBar(); } catch (e) { alertBox(e.message); }
  }
  $('#agent-new').addEventListener('click', () => { $('#agent-form').reset(); $('#agent-err').textContent = ''; $('#agent-dialog').showModal(); });
  $('#agent-cancel').addEventListener('click', e => { e.preventDefault(); $('#agent-dialog').close(); });
  $('#agent-create').addEventListener('click', async e => {
    e.preventDefault();
    const f = Object.fromEntries(new FormData($('#agent-form')));
    try {
      const r = await api('POST', '/agents', { name: f.name, role: f.role });
      $('#agent-dialog').close(); showToken(r.id, r.token); loadAgents(); window.antro.refreshBar();
    } catch (err) { $('#agent-err').textContent = err.message; }
  });
  const copy = (sel, btn) => $(btn).addEventListener('click', () => navigator.clipboard.writeText($(sel).textContent));
  copy('#token-value', '#token-copy'); copy('#token-config', '#token-copy-config');
  $('#token-close').addEventListener('click', () => { $('#token-dialog').close(); $('#token-value').textContent = ''; $('#token-config').textContent = ''; });

  // ---- rules
  async function loadRules() {
    const r = await api('GET', '/rules'), brands = (await api('GET', '/brands')).brands;
    const sel = (value, onchange) => el('select', { onchange: e => onchange(e.target.value) }, modes.map(([v, l]) => el('option', { value: v, selected: v === value }, l)));
    const rows = [];
    for (const b of brands) {
      const bRule = r.rules.find(x => x.scope === 'brand:' + b.ID) || { mode: 'ask', veto_hours: 12, daily_cap: 3 };
      const veto = el('input', { type: 'number', min: 0, max: 720, step: 0.5, value: bRule.veto_hours, title: 'Veto window in hours', onchange: e => save({ scope: 'brand:' + b.ID, mode: bRule.mode, veto_hours: +e.target.value }) });
      const cap = el('input', { type: 'number', min: 0, max: 100, value: bRule.daily_cap, title: 'Most agent posts a day that may approve themselves', onchange: e => save({ scope: 'brand:' + b.ID, mode: bRule.mode, daily_cap: +e.target.value }) });
      rows.push(el('tr.brand-row', el('td', el('i.swatch', { dataset: { color: b.Color } }), ' ', el('b', b.Name), el('div.small.muted', 'Whole brand')),
        el('td', sel(bRule.mode, v => save({ scope: 'brand:' + b.ID, mode: v, clear_accounts: true }))), el('td', veto), el('td', cap)));
      for (const a of r.effective.filter(x => x.brand_id === b.ID)) {
        rows.push(el('tr', el('td.indent', a.platform + ' · ' + a.account_name, a.source === 'account' ? el('span.badge', 'own rule') : null),
          el('td', sel(a.mode, v => save({ scope: 'account:' + a.account_id, mode: v }))),
          el('td.small', a.mode === 'auto' ? a.veto_hours + ' h' : '–'),
          el('td.small', a.source === 'account' ? el('button.btn.small.ghost', { onclick: () => save({ scope: 'account:' + a.account_id, inherit: true }) }, 'Follow brand') : '')));
      }
    }
    $('#rules-grid').replaceChildren(el('table.content-table', el('thead', el('tr', ...['', 'When an agent submits', 'Veto window (h)', 'Auto per day'].map(h => el('th', h)))), el('tbody', rows)));
    window.antro.paint($('#rules-grid'));
    const g = $('#guard-form');
    g.min_veto_hours.value = r.guardrails.min_veto_hours; g.quiet_hours.value = r.guardrails.quiet_hours || '';
  }
  async function save(rule) {
    try { await api('PUT', '/rules', rule); loadRules(); } catch (e) { alertBox(e.message); loadRules(); }
  }
  $('#guard-form').addEventListener('submit', async e => {
    e.preventDefault();
    const f = e.target, m = $('#guard-msg');
    try {
      await api('PUT', '/guardrails', { min_veto_hours: +f.min_veto_hours.value, quiet_hours: f.quiet_hours.value });
      m.className = 'form-msg small ok-text'; m.textContent = 'Saved.';
    } catch (err) { m.className = 'form-msg small err'; m.textContent = err.message; }
  });

  loadAgents().catch(e => alertBox(e.message));
  loadRules().catch(e => alertBox(e.message));
  setInterval(() => loadAgents().catch(() => { }), 15000);
})();
