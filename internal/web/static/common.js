// Helpers shared by the dashboard pages: API calls, DOM building, drop zones.
(function () {
  'use strict';
  const $ = (s, el = document) => el.querySelector(s);
  const $$ = (s, el = document) => [...el.querySelectorAll(s)];

  async function api(method, path, body) {
    const opt = { method, headers: {} };
    if (body !== undefined) {
      opt.body = JSON.stringify(body);
      opt.headers['Content-Type'] = 'application/json';
    }
    const res = await fetch('/api/v1' + path, opt);
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      const err = new Error((data.error && data.error.message) || res.statusText || 'antro did not answer');
      err.details = data.error && data.error.details;
      err.code = data.error && data.error.code;
      throw err;
    }
    return data;
  }

  // el('div.card', {title: 'x', onclick: fn}, child, 'text', ...) builds DOM
  // without innerHTML, so text from the person or an agent is never markup.
  function el(spec, attrs, ...kids) {
    const [tag, ...cls] = spec.split('.');
    const n = document.createElement(tag || 'div');
    if (cls.length) n.className = cls.join(' ');
    if (attrs && (typeof attrs !== 'object' || attrs instanceof Node || Array.isArray(attrs))) { kids.unshift(attrs); attrs = null; }
    for (const [k, v] of Object.entries(attrs || {})) {
      if (v === undefined || v === null || v === false) continue;
      if (k.startsWith('on')) n.addEventListener(k.slice(2), v);
      else if (k === 'dataset') Object.assign(n.dataset, v);
      else if (k in n && typeof v !== 'string') n[k] = v;
      else n.setAttribute(k, v === true ? '' : v);
    }
    for (const k of kids.flat()) if (k !== null && k !== undefined && k !== false) n.append(k instanceof Node ? k : String(k));
    return n;
  }

  function alertBox(text, where) {
    let box = $('#page-alert');
    if (!box) {
      box = el('div.banner.err-banner', { id: 'page-alert' });
      (where || $('main h1')).after(box);
    }
    box.textContent = text;
    box.scrollIntoView({ block: 'nearest' });
  }

  const sizeMB = n => (n / 1048576).toFixed(n < 10485760 ? 1 : 0) + ' MB';

  // dropZone wires a .drop element: drag and drop or "choose a file". The
  // browser never reveals a dropped file's path, so the file is copied into
  // antro's media folder and onDone gets the copy's path.
  function dropZone(zone, { accept, multiple, onStart, onDone, onError }) {
    const status = $('.drop-status', zone), bar = $('.bar', zone), fill = $('.bar i', zone);
    let picker = $('input[type=file]', zone);
    if (!picker) { picker = el('input', { type: 'file', accept, hidden: true, multiple: !!multiple }); zone.append(picker); }
    const ok = f => accept.split(',').some(a => a.endsWith('/*') ? f.type.startsWith(a.slice(0, -1)) : f.type === a);
    let chain = Promise.resolve(); // several files go one after the other
    const queue = files => files.forEach(f => { chain = chain.then(() => new Promise(done => send(f, done))); });
    function send(file, next = () => { }) {
      if (!ok(file)) { status.className = 'drop-status small err'; status.textContent = file.name + ' is not the right kind of file.'; next(); return; }
      const xhr = new XMLHttpRequest();
      xhr.open('POST', '/api/v1/media?name=' + encodeURIComponent(file.name));
      xhr.setRequestHeader('Content-Type', 'application/octet-stream');
      status.className = 'drop-status small muted';
      status.textContent = 'Copying ' + file.name + '…';
      if (bar) { bar.classList.remove('hidden'); fill.style.width = '0%'; }
      onStart && onStart(file);
      xhr.upload.onprogress = e => { if (e.lengthComputable && fill) fill.style.width = Math.floor(e.loaded * 100 / e.total) + '%'; };
      xhr.onloadend = () => {
        if (bar) bar.classList.add('hidden');
        next();
        let data = {}; try { data = JSON.parse(xhr.responseText); } catch (_) { }
        if (xhr.status === 201) {
          status.textContent = '✓ ' + file.name + ' (' + sizeMB(file.size) + ')';
          zone.classList.add('has-file');
          onDone(data.path, file);
        } else {
          const msg = 'Could not copy ' + file.name + ': ' + ((data.error && data.error.message) || xhr.statusText || 'antro did not answer');
          status.className = 'drop-status small err'; status.textContent = msg;
          onError && onError(msg);
        }
      };
      xhr.send(file);
    }
    const pick = $('[data-pick]', zone);
    if (pick) pick.addEventListener('click', e => { e.preventDefault(); picker.click(); });
    picker.addEventListener('change', () => { queue([...picker.files].slice(0, multiple ? 10 : 1)); picker.value = ''; });
    ['dragenter', 'dragover'].forEach(t => zone.addEventListener(t, e => { e.preventDefault(); zone.classList.add('over'); }));
    ['dragleave', 'drop'].forEach(t => zone.addEventListener(t, () => zone.classList.remove('over')));
    zone.addEventListener('drop', e => { e.preventDefault(); queue([...e.dataTransfer.files].slice(0, multiple ? 10 : 1)); });
  }

  // Inline styles are blocked by the page's CSP, so apply them here.
  function paint(root = document) {
    $$('[data-color]', root).forEach(n => { n.style.background = n.dataset.color; });
    $$('[data-pct]', root).forEach(n => { n.style.width = n.dataset.pct + '%'; });
  }
  paint();
  // A file dropped outside a drop zone shouldn't make the browser open it.
  ['dragover', 'drop'].forEach(t => document.addEventListener(t, e => { if (!e.target.closest || !e.target.closest('.drop')) e.preventDefault(); }));

  window.antro = { $, $$, api, el, alertBox, sizeMB, dropZone, paint };
})();
