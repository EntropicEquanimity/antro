// Content page: the table and the Create wizard (Files → Details → Accounts
// → Per account → Schedule → Review). The draft is saved in antro from the
// Details step on, so closing the wizard keeps it under Drafts.
(function () {
  'use strict';
  const { $, $$, api, el } = window.antro;

  $$('tr[data-href]').forEach(tr => tr.addEventListener('click', e => { if (!e.target.closest('a,button')) location.href = tr.dataset.href; }));

  const dlg = $('#wizard');
  const STEPS = ['Files', 'Details', 'Accounts', 'Per account', 'Schedule', 'Review'];
  const KINDS = {
    long: { label: 'Video', hint: '16:9, any length' },
    short: { label: 'Short', hint: 'Vertical 9:16 or square, up to 3 minutes' },
    carousel: { label: 'Carousel', hint: 'Up to 10 JPG images or clips (Instagram, Facebook)' },
  };
  let data = null; // brands, accounts, platforms
  let w = null;    // wizard state

  async function load() {
    if (data) return data;
    const [b, a, p] = await Promise.all([api('GET', '/brands'), api('GET', '/accounts'), api('GET', '/platforms')]);
    data = { brands: b.brands || [], accounts: a.accounts || [], platforms: {} };
    (p.platforms || []).forEach(x => { data.platforms[x.id] = x; });
    return data;
  }
  const caps = acct => (data.platforms[acct.Platform] || {}).capabilities || { Formats: {}, Fields: [] };
  const supports = (acct, kind) => !!(caps(acct).Formats || {})[kind];

  async function open(kind) {
    try { await load(); } catch (err) { window.antro.alertBox(err.message); return; }
    w = { step: 0, kind, slides: [], file: null, filePath: '', thumb: null, thumbPath: '', sent: {}, title: '', desc: '', tags: '',
      brand: (data.brands[0] || {}).ID || '', picked: null, posts: {}, sched: 'now', oneAt: '', perAt: {}, item: null, tab: null, busy: false };
    render();
    dlg.showModal();
  }
  $$('[data-create]').forEach(b => b.addEventListener('click', () => open(b.dataset.create)));
  const hash = location.hash.match(/^#create(?:-(long|short))?$/);
  if (hash) { history.replaceState(null, '', location.pathname + location.search); open(hash[1] || 'long'); }

  $('#wiz-close').addEventListener('click', () => {
    dlg.close();
    if (w && w.item) location.href = '/content/' + w.item.id;
  });
  $('#wiz-back').addEventListener('click', () => { if (w.step === 3) readPost(); if (w.step > 0) { w.step--; render(); } });
  $('#wiz-next').addEventListener('click', next);

  function err(msg, details) {
    const box = $('#wiz-err');
    box.textContent = '';
    if (!msg) return;
    const list = details && details.length ? details.map(p => p.message) : [msg];
    list.forEach(m => box.append(el('p', m)));
  }

  function canGo() {
    if (w.busy) return 'Working…';
    if (w.step === 0 && w.kind === 'carousel' && !w.slides.length) return 'Add at least one image to continue';
    if (w.step === 0 && w.kind !== 'carousel' && !w.filePath) return 'Add the video file to continue';
    if (w.step === 1 && !w.title.trim()) return 'A title is required';
    if (w.step === 2 && !pickedIDs().length) return 'Pick at least one account';
    return '';
  }
  const pickedIDs = () => [...(w.picked || new Set())];

  function render() {
    const steps = $('#wiz-steps');
    steps.textContent = '';
    STEPS.forEach((s, i) => steps.append(el('li.' + (i === w.step ? 'on' : i < w.step ? 'done' : 'todo'), el('b', i < w.step ? '✓' : String(i + 1)), s)));
    $('#wiz-title').textContent = w.title.trim() || 'New ' + KINDS[w.kind].label.toLowerCase();
    $('#wiz-sub').textContent = w.item ? 'Draft saved · nothing is sent anywhere until you confirm' : 'Draft · nothing is sent anywhere until you confirm';
    const body = $('#wiz-body');
    body.textContent = '';
    err('');
    [stepFiles, stepDetails, stepAccounts, stepPerAccount, stepSchedule, stepReview][w.step](body);
    updateFoot();
  }
  function updateFoot() {
    const hint = canGo();
    $('#wiz-hint').textContent = hint;
    $('#wiz-back').classList.toggle('hidden', w.step === 0);
    const nb = $('#wiz-next');
    if (w.step === STEPS.length - 1) {
      const ready = ((w.view && w.view.posts) || []).filter(p => p.state === 'draft' && !(p.problems || []).some(x => x.blocking));
      const all = ((w.view && w.view.posts) || []).filter(p => p.state === 'draft');
      nb.textContent = 'Confirm ' + ready.length + ' of ' + all.length;
      nb.disabled = !ready.length || w.busy;
    } else {
      nb.textContent = 'Next';
      nb.disabled = !!hint;
    }
  }

  // ---- step 1: files
  function stepFiles(body) {
    const kinds = el('div.kinds');
    Object.entries(KINDS).forEach(([k, K]) => {
      kinds.append(el('button.kind' + (w.kind === k ? '.on' : ''), { type: 'button', disabled: !!K.off || (!!w.item && k !== w.kind), onclick: () => { w.kind = k; render(); } },
        el('b', K.label), el('div.small.muted', K.hint)));
    });
    body.append(kinds);
    if (w.kind === 'carousel') return stepSlides(body);
    const zone = el('div.drop' + (w.filePath ? '.has-file' : ''),
      el('b', w.file ? '✓ ' + w.file : 'Drop the video file here'), ' ',
      el('span.muted', w.file ? '· drop another to replace it, or ' : 'or ', el('button.link', { type: 'button', dataset: { pick: '' } }, 'choose a file')),
      el('div.drop-status.small.muted'), el('div.bar.hidden', el('i')));
    body.append(zone);
    window.antro.dropZone(zone, {
      accept: 'video/*',
      onStart: () => { w.busy = true; updateFoot(); },
      onDone: (path, f) => {
        w.busy = false; w.filePath = path; w.file = f.name; w.dropped = true;
        if (!w.title) w.title = f.name.replace(/\.[^.]+$/, '').replace(/[_-]+/g, ' ').trim();
        render();
      },
      onError: () => { w.busy = false; updateFoot(); },
    });
    if (!w.dropped) {
      const path = el('input', { value: w.filePath, placeholder: 'C:\\Videos\\devlog.mp4', oninput: e => { w.filePath = e.target.value.trim(); w.file = w.filePath.split(/[\\/]/).pop(); updateFoot(); } });
      body.append(el('label', 'Or paste the full path of a video on this PC', path));
    }
    body.append(el('p.small.muted', 'antro copies the file into its media library, so you can move or delete the original afterwards.'));
  }

  function stepSlides(body) {
    const zone = el('div.drop' + (w.slides.length ? '.has-file' : ''),
      el('b', 'Drop up to 10 images or clips here'), ' ',
      el('span.muted', '(JPG images; Instagram does not take PNG) or ', el('button.link', { type: 'button', dataset: { pick: '' } }, 'choose files')),
      el('div.drop-status.small.muted'), el('div.bar.hidden', el('i')));
    body.append(zone);
    window.antro.dropZone(zone, {
      accept: 'image/jpeg,image/png,video/*', multiple: true,
      onStart: () => { w.busy = true; updateFoot(); },
      onDone: (path, f) => { w.busy = false; if (w.slides.length < 10) w.slides.push({ path, name: f.name }); if (!w.title) w.title = f.name.replace(/\.[^.]+$/, '').replace(/[_-]+/g, ' ').trim(); render(); },
      onError: () => { w.busy = false; updateFoot(); },
    });
    const list = el('ol.slides');
    w.slides.forEach((s, i) => list.append(el('li', s.name, ' ', el('button.link', { type: 'button', title: 'Move up', onclick: () => { if (i) { [w.slides[i - 1], w.slides[i]] = [w.slides[i], w.slides[i - 1]]; render(); } } }, '↑'), ' ',
      el('button.link', { type: 'button', title: 'Remove', onclick: () => { w.slides.splice(i, 1); render(); } }, '✕'))));
    body.append(list, el('p.small.muted', 'Slides appear in this order. A carousel with one image is posted as a single image.'));
  }

  // ---- step 2: details
  function counter(input, max) {
    const c = el('div.counter.small.muted');
    const upd = () => { const n = [...input.value].length; c.textContent = n + (max ? ' / ' + max : ' characters'); c.classList.toggle('err', !!max && n > max); };
    input.addEventListener('input', upd); upd();
    return c;
  }
  function stepDetails(body) {
    if (data.brands.length) {
      const seg = el('div.seg');
      data.brands.forEach(b => seg.append(el('button' + (w.brand === b.ID ? '.on' : ''), { type: 'button', onclick: () => { w.brand = b.ID; w.picked = null; render(); } }, el('i.swatch', { dataset: { color: b.Color } }), b.Name)));
      body.append(el('label', 'Brand'), seg);
    }
    const title = el('input', { value: w.title, maxlength: 200, oninput: e => { w.title = e.target.value; $('#wiz-title').textContent = w.title.trim() || 'New video'; updateFoot(); } });
    body.append(el('label', 'Title (required)', title), counter(title, 100));
    const desc = el('textarea', { rows: 7, placeholder: 'Tell viewers about it. Used as the description everywhere unless you change it per account.', oninput: e => { w.desc = e.target.value; } });
    desc.value = w.desc;
    body.append(el('label', 'Description', desc), counter(desc, 5000));
    body.append(el('label', 'Tags (comma separated)', el('input', { value: w.tags, placeholder: 'gamedev, indiedev, unity', oninput: e => { w.tags = e.target.value; } })));
    if (w.kind === 'carousel') { window.antro.paint(body); return; }
    const zone = el('div.drop.small-drop' + (w.thumbPath ? '.has-file' : ''),
      el('b', w.thumb ? '✓ ' + w.thumb : 'Drop a thumbnail here'), ' ',
      el('span.muted', '(optional, JPG or PNG up to 2 MB) or ', el('button.link', { type: 'button', dataset: { pick: '' } }, 'choose a file')),
      el('div.drop-status.small.muted'), el('div.bar.hidden', el('i')));
    body.append(zone);
    window.antro.dropZone(zone, {
      accept: 'image/png,image/jpeg',
      onStart: () => { w.busy = true; updateFoot(); },
      onDone: (path, f) => { w.busy = false; w.thumbPath = path; w.thumb = f.name; render(); },
      onError: () => { w.busy = false; updateFoot(); },
    });
    window.antro.paint(body);
  }

  // Save the item: create it the first time, then keep it in sync.
  async function saveItem() {
    const tags = w.tags.split(',').map(s => s.trim()).filter(Boolean);
    if (!w.item) {
      const media = w.kind === 'carousel' ? w.slides.map(x => ({ path: x.path, role: 'carousel_slide' })) : [{ path: w.filePath, role: 'main' }];
      if (w.thumbPath) media.push({ path: w.thumbPath, role: 'thumbnail' });
      w.item = await api('POST', '/content', { kind: w.kind, title: w.title, description: w.desc, tags, brand_id: w.brand, media });
      w.sent = { file: w.filePath, thumb: w.thumbPath, slides: w.slides.length };
      return;
    }
    await api('PATCH', '/content/' + w.item.id, { kind: w.kind, title: w.title, description: w.desc, tags, brand_id: w.brand });
    if (w.kind === 'carousel') {
      for (const x of w.slides.slice(w.sent.slides || 0)) await api('POST', '/content/' + w.item.id + '/media', { path: x.path, role: 'carousel_slide' });
      w.sent.slides = w.slides.length;
    } else if (w.filePath !== w.sent.file) { await api('POST', '/content/' + w.item.id + '/media', { path: w.filePath, role: 'main' }); w.sent.file = w.filePath; }
    if (w.thumbPath && w.thumbPath !== w.sent.thumb) { await api('POST', '/content/' + w.item.id + '/media', { path: w.thumbPath, role: 'thumbnail' }); w.sent.thumb = w.thumbPath; }
  }

  // ---- step 3: accounts
  function stepAccounts(body) {
    if (!w.picked) {
      w.picked = new Set(data.accounts.filter(a => a.BrandID === w.brand && supports(a, w.kind) && a.Status === 'connected').map(a => a.ID));
    }
    body.append(el('p.small.muted', 'Pick where this ' + KINDS[w.kind].label.toLowerCase() + ' goes. Greyed accounts can\'t take this format.'));
    if (!data.accounts.length) {
      body.append(el('p', 'No accounts are connected yet. ', el('a', { href: '/accounts' }, 'Connect one on the Accounts page'), '.'));
    }
    data.brands.forEach(b => {
      const accts = data.accounts.filter(a => a.BrandID === b.ID);
      if (!accts.length) return;
      body.append(el('h3.brand-h', el('i.swatch', { dataset: { color: b.Color } }), b.Name));
      accts.forEach(a => {
        const ok = supports(a, w.kind);
        const name = (data.platforms[a.Platform] || {}).capabilities ? caps(a).Name : a.Platform;
        const note = !ok ? name + ' can\'t take a ' + KINDS[w.kind].label.toLowerCase()
          : a.Status !== 'connected' ? 'Needs reconnecting on the Accounts page' : caps(a).Formats[w.kind] + ' · ' + holdText(a);
        const box = el('input', { type: 'checkbox', checked: w.picked.has(a.ID), disabled: !ok, onchange: e => { e.target.checked ? w.picked.add(a.ID) : w.picked.delete(a.ID); updateFoot(); } });
        body.append(el('label.accpick' + (ok ? '' : '.dis'), box, el('div', el('b', name + ' · ' + a.DisplayName), ' ', el('span.muted.small', a.Handle || ''), el('div.small' + (ok && a.Status !== 'connected' ? '.warn-text' : '.muted'), note))));
      });
    });
    window.antro.paint(body);
  }
  function holdText(a) {
    const h = caps(a).Hold;
    return h === 'platform' ? caps(a).Name + ' releases it at the scheduled time; this PC can be off'
      : h === 'app' ? 'antro publishes it at the release time; this PC must be on' : 'You post it by hand after a reminder';
  }

  async function syncPosts() {
    const view = await api('GET', '/content/' + w.item.id);
    const have = new Map(view.posts.map(p => [p.account_id, p]));
    const add = pickedIDs().filter(id => !have.has(id));
    for (const p of view.posts) {
      if (!w.picked.has(p.account_id) && p.state === 'draft') await api('DELETE', '/posts/' + p.id);
    }
    if (add.length) await api('POST', '/content/' + w.item.id + '/posts', { posts: add.map(id => ({ account_id: id })) });
    w.view = await api('GET', '/content/' + w.item.id);
  }

  // ---- step 4: per account
  function stepPerAccount(body) {
    const list = w.view.posts.filter(p => p.state === 'draft');
    if (!w.tab || !list.some(p => p.id === w.tab)) w.tab = (list[0] || {}).id;
    const tabs = el('div.ptabs');
    list.forEach(p => tabs.append(el('button.ptab' + (p.id === w.tab ? '.on' : ''), { type: 'button', onclick: () => { readPost(); w.tab = p.id; render(); } }, p.platform_name + ' · ' + p.account_name)));
    body.append(tabs);
    const p = list.find(x => x.id === w.tab);
    if (!p) return;
    const acct = data.accounts.find(a => a.ID === p.account_id) || {};
    const c = caps(acct);
    const st = w.posts[p.id] || (w.posts[p.id] = { title: p.title, caption: p.caption, settings: Object.assign({}, p.settings) });
    const form = el('form.post-form', { id: 'post-form', onsubmit: e => e.preventDefault() });
    if (c.TitleLimit) {
      const t = el('input', { name: 'title', value: st.title, placeholder: w.title });
      form.append(el('label', 'Title on ' + c.Name + ' (empty = "' + w.title + '")', t), counter(t, c.TitleLimit));
    }
    const cap = el('textarea', { name: 'caption', rows: 5, placeholder: w.desc || 'Same description as the item' });
    cap.value = st.caption;
    form.append(el('label', (c.TitleLimit ? 'Description' : 'Caption') + ' on ' + c.Name + ' (empty = the item\'s description)', cap), counter(cap, c.CaptionLimit));
    (c.Fields || []).forEach(f => form.append(fieldInput(f, st.settings[f.key])));
    body.append(form);
  }
  function fieldInput(f, val) {
    const help = f.help ? el('div.small.muted', f.help) : null;
    if (f.kind === 'bool' && f.required) {
      const name = 's_' + f.key;
      return el('fieldset', el('legend', f.label + ' (required)'),
        el('label.inline', el('input', { type: 'radio', name, value: 'no', checked: val === false }), 'No'),
        el('label.inline', el('input', { type: 'radio', name, value: 'yes', checked: val === true }), 'Yes'), help);
    }
    if (f.kind === 'bool') return el('label.inline', el('input', { type: 'checkbox', name: 's_' + f.key, checked: val === undefined ? !!f.default : !!val }), f.label, help);
    if (f.kind === 'choice') {
      const sel = el('select', { name: 's_' + f.key });
      (f.choices || []).forEach((ch, i) => sel.append(el('option', { value: ch, selected: String(val === undefined ? f.default : val) === ch }, (f.labels || [])[i] || ch)));
      return el('label', f.label, sel, help);
    }
    return el('label', f.label, el('input', { name: 's_' + f.key, value: val === undefined ? (f.default || '') : val }), help);
  }
  // readPost copies the per-account form into the wizard state.
  function readPost() {
    const form = $('#post-form');
    if (!form || !w.tab) return;
    const st = w.posts[w.tab];
    if (form.title) st.title = form.title.value;
    st.caption = form.caption.value;
    $$('[name^="s_"]', form).forEach(i => {
      const k = i.name.slice(2);
      if (i.type === 'radio') { if (i.checked) st.settings[k] = i.value === 'yes'; }
      else if (i.type === 'checkbox') st.settings[k] = i.checked;
      else st.settings[k] = i.value;
    });
  }
  async function savePosts() {
    for (const [id, st] of Object.entries(w.posts)) {
      await api('PATCH', '/posts/' + id, { title: st.title, caption: st.caption, settings: st.settings });
    }
  }

  // ---- step 5: schedule
  function stepSchedule(body) {
    const list = w.view.posts.filter(p => p.state === 'draft');
    const radio = (v, title, hint, extra) => el('label.radio-card' + (w.sched === v ? '.on' : ''),
      el('input', { type: 'radio', name: 'sched', checked: w.sched === v, onchange: () => { w.sched = v; render(); } }),
      el('div.grow', el('b', title), el('div.small.muted', hint), extra || null));
    const zone = document.body.dataset.zone || '';
    const one = el('input', { type: 'datetime-local', value: w.oneAt, oninput: e => { w.oneAt = e.target.value; } });
    body.append(radio('now', 'Release when I confirm', 'The upload starts straight away and the video goes live when it is done.'));
    body.append(radio('one', 'Schedule one time for every account', 'YouTube keeps it private until then, even if this PC is off.', w.sched === 'one' ? el('div.row', one, el('span.small.muted', zone)) : null));
    body.append(radio('per', 'Different time per account', 'For example YouTube at 20:00 and another platform the next morning.'));
    if (w.sched === 'per') {
      list.forEach(p => body.append(el('div.row.per-row', el('span.grow', p.platform_name + ' · ' + p.account_name),
        el('input', { type: 'datetime-local', value: w.perAt[p.id] || w.oneAt, oninput: e => { w.perAt[p.id] = e.target.value; } }), el('span.small.muted', zone))));
    }
    body.append(el('p.small.muted', 'YouTube can only schedule a video to go public. Times are in ' + (zone || 'antro\'s time zone') + '.'));
  }
  async function saveSchedule() {
    for (const p of w.view.posts.filter(p => p.state === 'draft')) {
      const at = w.sched === 'now' ? null : w.sched === 'one' ? w.oneAt : (w.perAt[p.id] || w.oneAt);
      if (w.sched !== 'now' && !at) throw new Error('Pick a release time' + (w.sched === 'per' ? ' for ' + p.account_name : '') + '.');
      await api('PATCH', '/posts/' + p.id, { release_at: at });
    }
  }

  // ---- step 6: review
  function stepReview(body) {
    const v = w.view;
    const main = v.media.find(m => m.role === 'main'), thumb = v.media.find(m => m.role === 'thumbnail');
    body.append(el('div.review-head',
      thumb ? el('img.thumb', { src: thumb.url, alt: '' }) : el('div.thumb.ph', KINDS[v.kind].label),
      el('div', el('b', v.title), el('div.small.muted', KINDS[v.kind].label + (main ? ' · ' + main.filename + ' · ' + window.antro.sizeMB(main.bytes) : '')))));
    body.append(el('h3', 'When you press Confirm, antro will:'));
    const ul = el('ul.plan');
    v.posts.filter(p => p.state === 'draft').forEach(p => {
      const probs = (p.problems || []).filter(x => x.blocking);
      ul.append(el('li' + (probs.length ? '.blocked' : ''), el('div', p.plan || (p.platform_name + ' · ' + p.account_name)),
        probs.length ? el('div.probs', probs.map(x => el('div', x.message))) : null));
    });
    body.append(ul);
    if (v.posts.some(p => (p.problems || []).some(x => x.blocking))) {
      body.append(el('p.small.muted', 'Accounts with problems stay as drafts. Go back to fix them, or close and fix them on the item\'s page.'));
    }
  }

  async function next() {
    if (canGo()) return;
    w.busy = true; updateFoot();
    try {
      switch (w.step) {
        case 1: await saveItem(); break;
        case 2: await syncPosts(); break;
        case 3: readPost(); await savePosts(); break;
        case 4: await saveSchedule(); w.view = await api('GET', '/content/' + w.item.id); break;
        case 5: {
          const ids = w.view.posts.filter(p => p.state === 'draft' && !(p.problems || []).some(x => x.blocking)).map(p => p.id);
          await api('POST', '/content/' + w.item.id + '/confirm', { post_ids: ids });
          location.href = '/content/' + w.item.id;
          return;
        }
      }
      w.busy = false;
      w.step++;
      render();
    } catch (e) {
      w.busy = false;
      updateFoot();
      err(e.message, e.details);
    }
  }
})();
