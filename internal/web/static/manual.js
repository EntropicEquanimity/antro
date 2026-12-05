// Manual queue: kits for X and TikTok. Copy text, show files, open the site,
// tick the checklist, then Mark as posted.
(function () {
  'use strict';
  const { $, api, el, alertBox, fmtTime } = window.antro;
  const waitingBox = $('#manual-waiting'), loggedBox = $('#manual-logged');
  let canReveal = true, typing = false, armed = null;

  async function load() {
    if (typing) return; // don't rebuild the cards while someone is typing a link
    try { render(await api('GET', '/manual')); } catch (e) { alertBox(e.message); }
  }

  async function copy(text, btn) {
    try { await navigator.clipboard.writeText(text); } catch (_) {
      const t = el('textarea', { value: text });
      document.body.append(t); t.select(); document.execCommand('copy'); t.parentNode.removeChild(t);
    }
    const old = btn.textContent; btn.textContent = 'Copied ✓';
    setTimeout(() => { btn.textContent = old; }, 1500);
  }

  function dueBadge(v) {
    const rel = v.post.release_at;
    if (v.due) return el('span.badge.warn', rel ? 'Due since ' + fmtTime(rel) : 'Post it now');
    return el('span.badge', 'Post at ' + fmtTime(rel));
  }

  const numField = (name, label) => el('label.inline.small', label + ' ', el('input', { name, type: 'number', min: '0', step: '1' }));

  function waitingCard(v) {
    const p = v.post, k = v.kit;
    const over = k.limit && k.count > k.limit;
    const msg = el('span.form-msg.small');
    const link = el('input', { name: 'link', type: 'url', placeholder: 'https://… link to your post (optional)' });
    link.classList.add('grow');
    const stats = el('details.small', el('summary.muted', 'Add numbers (optional)'),
      el('div.row', numField('views', 'Views'), numField('likes', 'Likes'), numField('comments', 'Comments')));
    link.addEventListener('focus', () => { typing = true; });
    link.addEventListener('blur', () => { typing = false; });
    return el('article.card.manual', { dataset: { post: p.id } },
      el('header.row.between',
        el('div', el('h2', p.platform_name + ' · ' + p.account_name), el('div.small.muted', v.brand_name + ' · ' + (v.item_title || '(untitled)'))),
        dueBadge(v)),
      (k.warnings || []).length ? el('div.probs', k.warnings.map(w => el('div', w))) : null,
      el('label', 'Text to paste ', el('span.small.' + (over ? 'err' : 'muted'), k.limit ? k.count + ' / ' + k.limit : '')),
      el('textarea', { readOnly: true, rows: Math.min(10, Math.max(3, k.text.split('\n').length + 1)), value: k.text }),
      el('div.row',
        el('button.btn.primary', { type: 'button', onclick: e => copy(k.text, e.currentTarget) }, 'Copy text'),
        el('a.btn', { href: k.open_url, target: '_blank', rel: 'noopener' }, k.open_label)),
      k.files.length ? el('div', el('b.small', 'Files, in this order:'),
        el('ol.files', k.files.map((f, i) => el('li', f.name + ' ',
          canReveal ? el('button.link.small', { type: 'button', onclick: () => reveal(p.id, i) }, 'Show in folder') : null)))) : null,
      el('ul.checklist', k.checklist.map(c => el('li', el('label.inline', el('input', { type: 'checkbox' }), ' ' + c)))),
      el('form.row.post-log', { onsubmit: e => { e.preventDefault(); done(p.id, link, stats, msg); } },
        link, el('button.btn.primary', { type: 'submit' }, 'Mark as posted')),
      stats, msg,
      el('div.row.small',
        el('a', { href: '/content/' + p.item_id }, 'Edit text or settings'),
        el('button.link.danger', { type: 'button', onclick: () => skip(p.id, msg) }, 'Skip this post')));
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
    waitingBox.replaceChildren(...(r.waiting.length ? r.waiting.map(waitingCard)
      : [el('div.card.empty', el('p', el('b', 'Nothing to post by hand.')), el('p.muted', 'Confirm a post for an X or TikTok account and its kit shows up here.'))]));
    loggedBox.replaceChildren(...(r.logged.length ? r.logged.map(loggedCard) : [el('p.muted.small', 'Nothing logged yet.')]));
    if (window.antro.refreshBar) window.antro.refreshBar();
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
    try { typing = false; await api('POST', '/posts/' + id + '/posted', body); await load(); } catch (e) { msg.className = 'form-msg small err'; msg.textContent = e.message; }
  }

  async function undo(id) { try { await api('POST', '/posts/' + id + '/reopen'); await load(); } catch (e) { alertBox(e.message); } }

  // Two presses instead of a blocking confirm().
  async function skip(id, msg) {
    if (armed !== msg) {
      armed = msg; msg.className = 'form-msg small err'; msg.textContent = 'Press "Skip this post" again to skip it. It won\'t be posted.';
      setTimeout(() => { if (armed === msg) { armed = null; msg.textContent = ''; } }, 4000);
      return;
    }
    armed = null;
    try { await api('POST', '/posts/' + id + '/cancel'); await load(); } catch (e) { alertBox(e.message); }
  }

  load();
  setInterval(load, 20000);
})();
