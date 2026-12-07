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
  $$('.brand-profile-form').forEach(f => {
    f.addEventListener('submit', async e => {
      e.preventDefault();
      const m = $('.form-msg', f);
      m.textContent = 'Saving…';
      try {
        await api('PUT', '/brands/' + f.dataset.brandProfile + '/profile', {
          niche: f.niche.value.trim(),
          audience: f.audience.value.trim(),
          tone: f.tone.value.trim(),
          notes: f.notes.value.trim(),
        });
        m.textContent = 'Saved.'; m.className = 'form-msg small ok';
      } catch (err) { m.textContent = err.message; m.className = 'form-msg small err'; }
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

  // Google app wizard: one step at a time. The person ticks each step (antro
  // cannot see inside Google's pages); the last one ticks itself when the file is saved.
  $$('.gwiz').forEach(ol => {
    const steps = $$('li', ol), nav = $('[data-wiz-nav="' + ol.dataset.wiz + '"]');
    const key = 'antro.wiz.' + ol.dataset.wiz;
    let i = Math.min(Number(localStorage.getItem(key)) || 0, steps.length - 1);
    const next = $('[data-wiz-next]', nav), back = $('[data-wiz-back]', nav), count = $('[data-wiz-count]', nav);
    let skip = null;
    function show() {
      steps.forEach((li, n) => li.classList.toggle('hidden', n !== i));
      count.textContent = 'Step ' + (i + 1) + ' of ' + steps.length;
      back.classList.toggle('hidden', i === 0);
      next.classList.toggle('hidden', i === steps.length - 1);
      if (i === 3 && !skip) { // the "Publish app" step
        skip = document.createElement('button'); skip.type = 'button'; skip.className = 'btn ghost small'; skip.textContent = 'Skip (use test users)';
        skip.addEventListener('click', () => go(1)); next.before(skip);
      }
      if (skip) skip.classList.toggle('hidden', i !== 3);
      next.textContent = i === 3 ? 'I published it, next' : 'Done, next step';
      localStorage.setItem(key, String(i));
    }
    async function go(d, confirmed) {
      if (d > 0 && i === 3 && confirmed) {
        try { await api('PUT', '/prefs', { google_published: true }); } catch (_) { /* the Setup guide can record it later */ }
      }
      i = Math.max(0, Math.min(steps.length - 1, i + d)); show();
    }
    next.addEventListener("click", () => go(1, true));
    back.addEventListener('click', () => go(-1));
    nav.classList.remove('hidden'); show();
  });

  // Google app file: found in Downloads, or dropped on the page.
  $$('[data-found]').forEach(async box => {
    const name = box.dataset.found;
    try {
      const r = await api('GET', '/platform-apps/' + name + '/found');
      if (!r.found) return;
      $('[data-found-name]', box).textContent = r.name;
      box.classList.remove('hidden');
    } catch (_) { /* no lookup available: the drop box still works */ }
    $('[data-use-found]', box).addEventListener('click', async () => {
      const m = $('.form-msg', box); m.textContent = 'Saving…';
      try { await api('POST', '/platform-apps/' + name + '/found'); localStorage.setItem('antro.wiz.' + name, '4'); location.reload(); }
      catch (err) { m.textContent = err.message; m.className = 'form-msg small err'; }
    });
  });
  $$('[data-drop-app]').forEach(z => {
    const st = $('.drop-status', z);
    ['dragenter', 'dragover'].forEach(ev => z.addEventListener(ev, e => { e.preventDefault(); z.classList.add('over'); }));
    ['dragleave', 'drop'].forEach(ev => z.addEventListener(ev, e => { e.preventDefault(); z.classList.remove('over'); }));
    z.addEventListener('drop', async e => {
      const f = e.dataTransfer.files[0];
      if (!f) return;
      st.textContent = 'Saving ' + f.name + '…'; st.classList.remove('err');
      try { await api('PUT', '/platform-apps/' + z.dataset.dropApp, await f.text(), true); location.reload(); }
      catch (err) { st.textContent = err.message; st.classList.add('err'); }
    });
  });

  // "Reconnect" from the header link or a notification: start the sign-in at once.
  const rc = $('#reconnect-note');
  if (rc) {
    const b = $('[data-reconnect-id="' + rc.dataset.reconnect + '"]');
    if (b) b.click(); else rc.textContent = 'That channel is not waiting for a reconnect.';
  }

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
