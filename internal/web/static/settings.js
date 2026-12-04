// Settings page: self-update controls.
(function () {
  'use strict';
  const $ = (s, el = document) => el.querySelector(s);

  async function api(method, path, body) {
    const opt = { method, headers: {} };
    if (body !== undefined) { opt.body = JSON.stringify(body); opt.headers['Content-Type'] = 'application/json'; }
    const res = await fetch('/api/v1' + path, opt);
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error((data.error && data.error.message) || res.statusText);
    return data;
  }
  const msg = (el, text, err) => { if (!el) return; el.textContent = text; el.className = 'form-msg small' + (err ? ' err' : ''); };

  // Install and rollback restart antro; reload once a new copy answers.
  async function waitForRestart(text) {
    const before = await fetch('/api/v1/health').then(r => r.json()).catch(() => ({}));
    const ov = $('#sys-overlay');
    if (ov) { $('#sys-ov-title').textContent = text; $('#sys-ov-text').textContent = 'This page reloads when antro is back.'; ov.classList.remove('hidden'); }
    for (let i = 0; i < 240; i++) {
      await new Promise(r => setTimeout(r, 500));
      const h = await fetch('/api/v1/health', { cache: 'no-store' }).then(r => r.ok ? r.json() : null).catch(() => null);
      if (h && h.instance && h.instance !== before.instance) { location.reload(); return; }
    }
    if (ov) $('#sys-ov-text').textContent = 'antro did not come back. Start it from the desktop shortcut; the log is in %APPDATA%\\antro\\logs.';
  }

  const check = $('#upd-check');
  if (check) check.addEventListener('click', async () => {
    check.disabled = true; msg($('#upd-msg'), 'Checking GitHub (and downloading if there is a new version)…');
    try { await api('POST', '/update/check'); location.reload(); }
    catch (e) { msg($('#upd-msg'), e.message, true); check.disabled = false; }
  });

  const install = $('#upd-install');
  if (install) install.addEventListener('click', async () => {
    install.disabled = true;
    try { await api('POST', '/update/install'); waitForRestart('Installing the update…'); }
    catch (e) { msg($('#upd-msg'), e.message, true); install.disabled = false; }
  });

  const rollback = $('#upd-rollback');
  if (rollback) rollback.addEventListener('click', async () => {
    rollback.disabled = true;
    try { await api('POST', '/update/rollback'); waitForRestart('Rolling back…'); }
    catch (e) { msg($('#upd-msg'), e.message, true); rollback.disabled = false; }
  });

  const mode = $('#upd-mode');
  if (mode) mode.addEventListener('change', async () => {
    try {
      await api('PUT', '/update/settings', { mode: mode.mode.value, include_prereleases: mode.pre.checked });
      msg($('#upd-msg'), 'Saved.');
    } catch (e) { msg($('#upd-msg'), e.message, true); }
  });

  const tok = $('#upd-token');
  if (tok) tok.addEventListener('submit', async e => {
    e.preventDefault();
    const m = $('.form-msg', tok);
    msg(m, 'Checking the token with GitHub…');
    try { await api('PUT', '/update/token', { token: tok.token.value }); location.reload(); }
    catch (err) { msg(m, err.message, true); }
  });
  const replace = $('#upd-token-replace');
  if (replace) replace.addEventListener('click', () => { tok.classList.remove('hidden'); tok.token.focus(); });
  const remove = $('#upd-token-remove');
  if (remove) remove.addEventListener('click', async () => {
    try { await api('DELETE', '/update/token'); location.reload(); } catch (e) { msg($('#upd-msg'), e.message, true); }
  });
})();
