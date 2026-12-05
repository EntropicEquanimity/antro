// Manual queue: one card per video, a tab per X/TikTok account. Each tab is a
// kit: copy the text and open the site in one press, drag the files, tick the
// numbered steps, then Mark as posted.
(function () {
  'use strict';
  const { $, api, el, alertBox, fmtTime } = window.antro;
  const waitingBox = $('#manual-waiting'), loggedBox = $('#manual-logged');
  let canReveal = true, typing = false, armed = null, last = '';
  const tabOf = {}; // item id -> post id of the chosen tab

  async function load() {
    if (typing) return; // don't rebuild the cards while someone is typing a link
    try {
      const r = await api('GET', '/manual');
      const sig = JSON.stringify(r);
      if (sig === last) return; // nothing changed: keep ticks, tabs and scroll as they are
      last = sig;
      render(r);
    } catch (e) { alertBox(e.message); }
  }

  async function copy(text, btn, label) {
    try { await navigator.clipboard.writeText(text); } catch (_) {
      const t = el('textarea', { value: text });
      document.body.append(t); t.select(); document.execCommand('copy'); t.parentNode.removeChild(t);
    }
    if (!btn) return;
    btn.textContent = 'Copied ✓';
    setTimeout(() => { btn.textContent = label; }, 1500);
  }

  function dueBadge(v) {
    const rel = v.post.release_at;
    if (v.due) return el('span.badge.warn', rel ? 'Due since ' + fmtTime(rel) : 'Post it now');
    return el('span.badge', 'Post at ' + fmtTime(rel));
  }

  const numField = (name, label) => el('label.inline.small', label + ' ', el('input', { name, type: 'number', min: '0', step: '1' }));
  const fileURL = (postID, i) => '/api/v1/posts/' + postID + '/kit/files/' + i;
  const ticksKey = id => 'antro.kit.' + id;
  const readTicks = id => { try { return JSON.parse(localStorage.getItem(ticksKey(id)) || '[]'); } catch (_) { return []; } };

  // A thumbnail of a kit file: the picture itself, or the first frame of a video.
  function thumb(postID, f, i) {
    if (f.role === 'video') return el('video.kit-thumb', { src: fileURL(postID, i) + '#t=0.5', muted: true, preload: 'metadata', playsInline: true });
    return el('img.kit-thumb', { src: fileURL(postID, i), alt: f.name, loading: 'lazy' });
  }

  // If the clipboard holds a link to the person's post, offer it instead of making them paste.
  const LINK_RE = /^https?:\/\/(?:[a-z0-9-]+\.)?(?:x\.com|twitter\.com|tiktok\.com)\/\S+$/i;
  async function clipboardLink() {
    try {
      const t = ((await navigator.clipboard.readText()) || '').trim();
      return LINK_RE.test(t) ? t : '';
    } catch (_) { return ''; } // no permission or no clipboard: just carry on
  }

  function kitBody(v) {
    const p = v.post, k = v.kit;
    const over = k.limit && k.count > k.limit;
    const msg = el('span.form-msg.small');
    const offer = el('div.row.small.hidden');
    const link = el('input', { name: 'link', type: 'url', placeholder: 'https://… link to your post (optional)' });
    link.classList.add('grow');
    const stats = el('details.small', el('summary.muted', 'Add numbers (optional)'),
      el('div.row', numField('views', 'Views'), numField('likes', 'Likes'), numField('comments', 'Comments')));
    link.addEventListener('focus', () => { typing = true; });
    link.addEventListener('blur', () => { typing = false; });

    const ticks = new Set(readTicks(p.id));
    const progress = el('span.small.muted');
    const steps = k.checklist.map((c, n) => {
      const box = el('input', { type: 'checkbox', checked: ticks.has(n) });
      const li = el('li', el('label.inline', box, ' ' + c));
      li.classList.toggle('ticked', ticks.has(n));
      box.addEventListener('change', () => {
        box.checked ? ticks.add(n) : ticks.delete(n);
        li.classList.toggle('ticked', box.checked);
        localStorage.setItem(ticksKey(p.id), JSON.stringify([...ticks]));
        progress.textContent = ticks.size + ' of ' + k.checklist.length + ' done';
      });
      return li;
    });
    progress.textContent = ticks.size + ' of ' + k.checklist.length + ' done';

    const finish = chosen => {
      if (chosen) link.value = chosen;
      done(p.id, link, stats, msg);
    };
    const onMark = async e => {
      e.preventDefault();
      if (!link.value.trim() && offer.classList.contains('hidden')) {
        const found = await clipboardLink();
        if (found) {
          offer.replaceChildren(el('span', 'Your clipboard has ', el('b', found), '. '),
            el('button.btn.primary.small', { type: 'button', onclick: () => finish(found) }, 'Use this link'),
            el('button.btn.ghost.small', { type: 'button', onclick: () => finish('') }, 'No, mark without a link'));
          offer.classList.remove('hidden');
          return;
        }
      }
      finish('');
    };

    return el('div.kit',
      (k.warnings || []).length ? el('div.probs', k.warnings.map(w => el('div', w))) : null,
      el('div.row',
        el('button.btn.primary.big', { type: 'button', onclick: () => { window.open(k.open_url, '_blank', 'noopener'); copy(k.text); } },
          'Copy text and ' + k.open_label.charAt(0).toLowerCase() + k.open_label.slice(1)),
        el('button.btn', { type: 'button', onclick: e => copy(k.text, e.currentTarget, 'Copy text only') }, 'Copy text only')),
      el('label', 'Text to paste ', el('span.small.' + (over ? 'err' : 'muted'), k.limit ? k.count + ' / ' + k.limit : '')),
      el('textarea', { readOnly: true, rows: Math.min(10, Math.max(3, k.text.split('\n').length + 1)), value: k.text }),
      k.files.length ? el('div', el('b.small', 'Files, in this order:'),
        el('div.kit-files', k.files.map((f, i) => el('figure.kit-file',
          thumb(p.id, f, i),
          el('figcaption.small', el('b', String(i + 1)), ' ' + f.name, ' ',
            canReveal ? el('button.link.small', { type: 'button', onclick: () => reveal(p.id, i) }, 'Show in folder') : null))))) : null,
      el('div.row.between', el('b.small', 'Steps'), progress),
      el('ol.checklist.steps', steps),
      el('form.row.post-log', { onsubmit: onMark }, link, el('button.btn.primary', { type: 'submit' }, 'Mark as posted')),
      offer, stats, msg,
      el('div.row.small',
        el('a', { href: '/content/' + p.item_id }, 'Edit text or settings'),
        el('button.link.danger', { type: 'button', onclick: () => skip(p.id, msg) }, 'Skip this post')));
  }

  // One card per video; the tabs are its X and TikTok posts.
  function groupCard(g) {
    const first = g[0];
    const itemID = first.post.item_id;
    const hash = location.hash.startsWith('#post-') ? location.hash.slice(6) : '';
    if (hash && g.some(v => v.post.id === hash)) tabOf[itemID] = hash;
    let cur = g.find(v => v.post.id === tabOf[itemID]) || g[0];
    const poster = first.kit.files.length ? thumb(first.post.id, first.kit.files[0], 0) : null;
    const head = el('header.row.between.kit-head');
    const tabs = el('div.tabs');
    const body = el('div.kit-body');
    const card = el('article.card.manual', { dataset: { item: itemID } }, head, tabs, body);
    const draw = () => {
      card.id = 'post-' + cur.post.id;
      head.replaceChildren(...[poster ? el('div.kit-poster', poster) : null,
        el('div.grow', el('h2', first.item_title || '(untitled)'), el('div.small.muted', first.brand_name + ' · ' + g.length + (g.length === 1 ? ' place to post' : ' places to post'))),
        dueBadge(cur)].filter(Boolean));
      tabs.replaceChildren(...g.map(v => el('button', { type: 'button', class: 'tab' + (v === cur ? ' on' : ''),
        onclick: () => { cur = v; tabOf[itemID] = v.post.id; draw(); } },
        v.post.platform_name + ' · ' + v.post.account_name)));
      body.replaceChildren(kitBody(cur));
    };
    draw();
    return card;
  }

  function loggedCard(v) {
    const p = v.post, s = v.stats || {};
    const nums = Object.keys(s).map(m => s[m].toLocaleString() + ' ' + m).join(' · ');
    return el('div.card.manual-done',
      el('div.row.between',
        el('div',
          el('b', p.platform_name + ' · ' + p.account_name), ' ',
          el('span.muted', (v.item_title || '(untitled)') + ' · posted ' + fmtTime(p.published_at)),
          p.permalink ? el('div.small', el('a', { href: p.permalink, target: '_blank', rel: 'noopener' }, p.permalink)) : el('div.small.muted', 'No link saved'),
          nums ? el('div.small.muted', nums) : null),
        el('button.btn.ghost.small', { type: 'button', onclick: () => undo(p.id) }, 'Undo')));
  }

  function render(r) {
    const groups = [], byItem = {};
    r.waiting.forEach(v => {
      const id = v.post.item_id;
      if (!byItem[id]) { byItem[id] = []; groups.push(byItem[id]); }
      byItem[id].push(v);
    });
    waitingBox.replaceChildren(...(groups.length ? groups.map(groupCard)
      : [el('div.card.empty', el('p', el('b', 'Nothing to post by hand.')), el('p.muted', 'Confirm a post for an X or TikTok account and its kit shows up here.'))]));
    loggedBox.replaceChildren(...(r.logged.length ? r.logged.map(loggedCard) : [el('p.muted.small', 'Nothing logged yet.')]));
    if (window.antro.refreshBar) window.antro.refreshBar();
    if (location.hash.startsWith('#post-')) {
      const t = document.getElementById(location.hash.slice(1));
      if (t) { t.scrollIntoView({ block: 'start' }); t.classList.add('flash'); setTimeout(() => t.classList.remove('flash'), 2500); }
    }
  }

  async function reveal(id, index) {
    try { await api('POST', '/posts/' + id + '/reveal', { index }); } catch (e) {
      if (e.code === 'not_found') canReveal = false; // an older server without the endpoint
      alertBox(e.message);
    }
  }

  async function done(id, link, stats, msg) {
    const body = { link: link.value.trim(), stats: {} };
    stats.querySelectorAll('input[type=number]').forEach(i => { if (i.value !== '') body.stats[i.name] = Number(i.value); });
    msg.className = 'form-msg small muted'; msg.textContent = 'Saving…';
    try {
      typing = false; await api('POST', '/posts/' + id + '/posted', body);
      localStorage.removeItem(ticksKey(id)); last = ''; await load();
    } catch (e) { msg.className = 'form-msg small err'; msg.textContent = e.message; }
  }

  async function undo(id) { try { await api('POST', '/posts/' + id + '/reopen'); last = ''; await load(); } catch (e) { alertBox(e.message); } }

  // Two presses instead of a blocking confirm().
  async function skip(id, msg) {
    if (armed !== msg) {
      armed = msg; msg.className = 'form-msg small err'; msg.textContent = 'Press "Skip this post" again to skip it. It won\'t be posted.';
      setTimeout(() => { if (armed === msg) { armed = null; msg.textContent = ''; } }, 4000);
      return;
    }
    armed = null;
    try { await api('POST', '/posts/' + id + '/cancel'); last = ''; await load(); } catch (e) { alertBox(e.message); }
  }

  window.addEventListener('hashchange', () => { last = ''; load(); });
  load();
  setInterval(load, 20000);
})();
