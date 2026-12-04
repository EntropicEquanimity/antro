// Accounts page: platform app setup, connect, sync, disconnect, test uploads.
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
  $$('.app-form').forEach(f => f.addEventListener('submit', async e => {
    e.preventDefault();
    const msg = $('.form-msg', f);
    msg.textContent = 'Saving…';
    try {
      await api('PUT', '/platform-apps/' + f.dataset.app, f.json.value.trim(), true);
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

  // Test upload dialog.
  const dlg = $('#upload-dialog'), form = $('#upload-form');
  $$('[data-upload]').forEach(b => b.addEventListener('click', () => {
    form.reset();
    $$('.drop').forEach(z => { z.classList.remove('has-file', 'over'); $('.drop-status', z).textContent = ''; });
    form.account.value = b.dataset.upload;
    $('#upload-to').textContent = b.dataset.name;
    $('#upload-problems').textContent = '';
    dlg.showModal();
  }));
  // Drop zones: browsers never reveal a dropped file's path, so the file is
  // copied into antro's media folder and the copy's path fills the field.
  let copying = 0;
  const sizeMB = n => (n / 1048576).toFixed(1) + ' MB';
  function sendFile(zone, file) {
    const input = form[zone.dataset.drop], status = $('.drop-status', zone), bar = $('.bar', zone), fill = $('.bar i', zone);
    const accept = zone.dataset.accept.split(',');
    const ok = accept.some(a => a.endsWith('/*') ? file.type.startsWith(a.slice(0, -1)) : file.type === a);
    if (!ok) { status.textContent = file.name + ' is not the right kind of file.'; status.className = 'drop-status small err'; return; }
    const xhr = new XMLHttpRequest();
    xhr.open('POST', '/api/v1/media?name=' + encodeURIComponent(file.name));
    xhr.setRequestHeader('Content-Type', 'application/octet-stream');
    status.className = 'drop-status small muted';
    status.textContent = 'Copying ' + file.name + '…';
    bar.classList.remove('hidden'); fill.style.width = '0%';
    copying++; $('#upload-go').disabled = true;
    xhr.upload.onprogress = e => { if (e.lengthComputable) fill.style.width = Math.floor(e.loaded * 100 / e.total) + '%'; };
    xhr.onloadend = () => {
      copying--; if (!copying) $('#upload-go').disabled = false;
      bar.classList.add('hidden');
      let data = {}; try { data = JSON.parse(xhr.responseText); } catch (_) {}
      if (xhr.status === 201) {
        input.value = data.path;
        status.textContent = '✓ ' + file.name + ' (' + sizeMB(file.size) + ')';
        zone.classList.add('has-file');
        if (zone.dataset.drop === 'file' && !form.title.value) form.title.value = file.name.replace(/\.[^.]+$/, '').replace(/[_-]+/g, ' ');
      } else {
        status.className = 'drop-status small err';
        status.textContent = 'Could not copy ' + file.name + ': ' + ((data.error && data.error.message) || xhr.statusText || 'antro did not answer');
      }
    };
    xhr.send(file);
  }
  $$('.drop').forEach(zone => {
    const picker = $('input[type=file]', zone);
    $('[data-pick]', zone).addEventListener('click', () => picker.click());
    picker.addEventListener('change', () => { if (picker.files[0]) sendFile(zone, picker.files[0]); picker.value = ''; });
    ['dragenter', 'dragover'].forEach(t => zone.addEventListener(t, e => { e.preventDefault(); zone.classList.add('over'); }));
    ['dragleave', 'drop'].forEach(t => zone.addEventListener(t, () => zone.classList.remove('over')));
    zone.addEventListener('drop', e => { e.preventDefault(); const f = e.dataTransfer.files[0]; if (f) sendFile(zone, f); });
  });
  // A file dropped beside a zone shouldn't make the browser open it.
  ['dragover', 'drop'].forEach(t => dlg.addEventListener(t, e => e.preventDefault()));

  // YouTube can only schedule a video to go public.
  form.release_at.addEventListener('change', () => {
    if (form.release_at.value) form.privacy.value = 'public';
  });
  form.addEventListener('submit', async e => {
    if (e.submitter && e.submitter.value === 'cancel') return;
    e.preventDefault();
    const f = form, go = $('#upload-go');
    const body = {
      file: f.file.value, thumbnail: f.thumbnail.value, format: f.format.value,
      title: f.title.value, description: f.description.value,
      tags: f.tags.value.split(',').map(s => s.trim()).filter(Boolean),
      release_at: f.release_at.value,
      fields: {
        privacy: f.privacy.value,
        made_for_kids: f.made_for_kids.value === 'yes',
        synthetic_media: f.synthetic_media.checked,
        notify_subscribers: f.notify_subscribers.checked,
        shorts_hashtag: false,
      },
    };
    go.disabled = true;
    try {
      await api('POST', '/accounts/' + f.account.value + '/uploads', body);
      dlg.close();
      poll();
    } catch (err) {
      const box = $('#upload-problems');
      box.textContent = '';
      const list = err.details && err.details.length ? err.details.map(p => p.message) : [err.message];
      list.forEach(m => { const p = document.createElement('p'); p.textContent = m; box.append(p); });
    } finally { go.disabled = false; }
  });

  // Upload list with live progress.
  let timer = null;
  const fmtMB = n => (n / 1048576).toFixed(1) + ' MB';
  async function poll() {
    clearTimeout(timer);
    let data;
    try { data = await api('GET', '/uploads'); } catch { return; }
    const list = $('#upload-list');
    if (!data.uploads.length) return;
    list.textContent = '';
    let active = false;
    data.uploads.forEach(j => {
      const row = document.createElement('div');
      row.className = 'upload ' + j.state;
      const title = document.createElement('div');
      title.innerHTML = '<b></b> <span class="muted small"></span>';
      title.firstChild.textContent = j.title;
      const pct = j.total ? Math.floor(j.sent * 100 / j.total) : 0;
      let status = { queued: 'Waiting…', uploading: 'Uploading ' + pct + '% (' + fmtMB(j.sent) + ' of ' + fmtMB(j.total) + ')', done: 'Done', failed: 'Failed' }[j.state];
      title.lastChild.textContent = status;
      row.append(title);
      if (j.state === 'uploading' || j.state === 'queued') {
        active = true;
        const bar = document.createElement('div'); bar.className = 'bar';
        const i = document.createElement('i'); i.style.width = pct + '%'; bar.append(i); row.append(bar);
      }
      const note = document.createElement('div'); note.className = 'small';
      if (j.state === 'done' && j.result) {
        const a = document.createElement('a'); a.href = j.result.Permalink; a.target = '_blank'; a.rel = 'noopener'; a.textContent = j.result.Permalink;
        note.append(a, document.createTextNode(' · ' + j.result.State + (j.result.ReleaseAt ? ' · releases ' + new Date(j.result.ReleaseAt).toLocaleString() : '')));
        (j.result.Warnings || []).forEach(w => { const p = document.createElement('p'); p.className = 'warn-text'; p.textContent = w; note.append(p); });
      } else if (j.state === 'failed') {
        note.className = 'small err'; note.textContent = j.error;
      }
      row.append(note);
      list.append(row);
    });
    if (active) timer = setTimeout(poll, 1000);
  }
  poll();
})();
