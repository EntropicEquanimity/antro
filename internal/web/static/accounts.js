// Accounts page: platform app setup, brands, connect, sync, disconnect.
(function () {
  'use strict';
  const $ = (s, el = document) => el.querySelector(s);
  const $$ = (s, el = document) => [...el.querySelectorAll(s)];

  // Inline styles are blocked by the page's CSP, so apply them here.
  $$('[data-color]').forEach(el => { el.style.background = el.dataset.color; });
  $$('[data-pct]').forEach(el => { el.style.width = el.dataset.pct + '%'; });

  async function api(method, path, body, raw) {
    const opt = { method, headers: {} };
    if (body !== undefined) {
      opt.body = raw ? body : JSON.stringify(body);
      opt.headers['Content-Type'] = 'application/json';
    }
    const res = await fetch('/api/v1' + path, opt);
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      const err = new Error((data.error && data.error.message) || res.statusText);
      err.details = data.error && data.error.details;
      throw err;
    }
    return data;
  }

  // Step 1: save the platform app JSON.
  $$('[data-toggle]').forEach(b => b.addEventListener('click', () => $('#' + b.dataset.toggle).classList.toggle('hidden')));
  $$('[data-reveal]').forEach(b => b.addEventListener('click', () => {
    const i = b.parentElement.querySelector('input'); const show = i.type === 'password';
    i.type = show ? 'text' : 'password'; b.textContent = show ? 'Hide' : 'Show';
  }));
  $$('.app-form').forEach(f => f.addEventListener('submit', async e => {
    e.preventDefault();
    const msg = $('.form-msg', f);
    msg.textContent = 'Saving…';
    try {
      let body;
      if (f.dataset.keys) {
        const o = {};
        f.dataset.keys.trim().split(/\s+/).forEach(k => { o[k] = f.elements[k].value.trim(); });
        body = JSON.stringify(o);
      } else body = f.json.value.trim();
      await api('PUT', '/platform-apps/' + f.dataset.app, body, true);
      location.reload();
    } catch (err) { msg.textContent = err.message; msg.className = 'form-msg err'; }
  }));

  // Brands: rename inline, add new.
  $$('[data-rename]').forEach(b => b.addEventListener('click', () => {
    const f = $('.rename-form[data-brand="' + b.dataset.rename + '"]');
    f.classList.remove('hidden'); f.name.focus(); f.name.select();
  }));
  $$('.rename-form').forEach(f => {
    $('[data-cancel]', f).addEventListener('click', () => f.classList.add('hidden'));
    f.addEventListener('submit', async e => {
      e.preventDefault();
      try { await api('PATCH', '/brands/' + f.dataset.brand, { name: f.name.value, color: f.color.value }); location.reload(); }
      catch (err) { const m = $('.form-msg', f); m.textContent = err.message; m.className = 'form-msg small err'; }
    });
  });
  const add = $('#add-brand');
  if (add) add.addEventListener('submit', async e => {
    e.preventDefault();
    try { await api('POST', '/brands', { name: add.name.value }); location.reload(); }
    catch (err) { const m = $('.form-msg', add); m.textContent = err.message; m.className = 'form-msg small err'; }
  });

  // Connect opens the platform's sign-in in this tab; it comes back to /accounts.
  $$('[data-connect]').forEach(b => b.addEventListener('click', async () => {
    b.disabled = true;
    try {
      const r = await api('POST', '/accounts/connect', { platform: b.dataset.connect, brand_id: b.dataset.brand });
      location.href = r.auth_url;
    } catch (err) { alertBox(err.message); b.disabled = false; }
  }));

  // X and TikTok: no sign-in, antro only needs the handle.
  $$('.add-manual').forEach(f => f.addEventListener('submit', async e => {
    e.preventDefault();
    const m = $('.form-msg', f);
    try { await api('POST', '/accounts/manual', { platform: f.dataset.platform, brand_id: f.dataset.brand, handle: f.handle.value }); location.reload(); }
    catch (err) { m.textContent = err.message; m.className = 'form-msg small err'; }
  }));

  $$('[data-sync]').forEach(b => b.addEventListener('click', async () => {
    b.disabled = true; b.textContent = 'Syncing…';
    try { await api('POST', '/accounts/' + b.dataset.sync + '/sync'); location.reload(); }
    catch (err) { alertBox(err.message); b.disabled = false; b.textContent = 'Sync'; }
  }));

  $$('[data-disconnect]').forEach(b => b.addEventListener('click', async () => {
    if (b.dataset.armed !== '1') { // two clicks instead of a blocking confirm()
      b.dataset.armed = '1'; b.textContent = 'Click again to disconnect';
      setTimeout(() => { b.dataset.armed = ''; b.textContent = 'Disconnect'; }, 4000);
      return;
    }
    try { await api('DELETE', '/accounts/' + b.dataset.disconnect); location.reload(); }
    catch (err) { alertBox(err.message); }
  }));

  function alertBox(text) {
    let el = $('#page-alert');
    if (!el) {
      el = document.createElement('div');
      el.id = 'page-alert';
      el.className = 'banner err-banner';
      $('main h1').after(el);
    }
    el.textContent = text;
    el.scrollIntoView({ block: 'nearest' });
  }

})();
