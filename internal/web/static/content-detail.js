// Content detail: edit the item, edit each account's post, confirm, cancel,
// retry, and watch uploads live.
(function () {
  'use strict';
  const { $, $$, api, el, alertBox } = window.antro;
  const root = $('#detail');
  if (!root) return;
  const item = root.dataset.item;
  const reload = () => location.reload();
  const fail = (e, where) => {
    const msg = e.details && e.details.length ? e.details.map(p => p.message).join(' ') : e.message;
    if (where) { where.textContent = msg; where.className = 'form-msg small err'; } else alertBox(msg);
  };

  // Character counters for fields with a limit.
  $$('[data-max]').forEach(i => {
    const max = +i.dataset.max;
    if (!max) return;
    const c = el('div.counter.small.muted');
    i.after(c);
    const upd = () => { const n = [...i.value].length; c.textContent = n + ' / ' + max; c.classList.toggle('err', n > max); };
    i.addEventListener('input', upd); upd();
  });

  // Replace the video or thumbnail.
  $$('.drop[data-role]').forEach(zone => window.antro.dropZone(zone, {
    accept: zone.dataset.accept,
    onDone: async path => {
      try { await api('POST', '/content/' + item + '/media', { path, role: zone.dataset.role }); reload(); }
      catch (e) { const s = $('.drop-status', zone); s.className = 'drop-status small err'; s.textContent = e.message; }
    },
  }));

  $$('[data-drop-slide]').forEach(b => b.addEventListener('click', () => {
    b.disabled = true;
    api('DELETE', '/media/' + b.dataset.dropSlide).then(reload, e => { b.disabled = false; fail(e); });
  }));

  // Item form.
  const form = $('#item-form');
  form.addEventListener('submit', async e => {
    e.preventDefault();
    const msg = $('.form-msg', form);
    msg.className = 'form-msg small muted'; msg.textContent = 'Saving…';
    const body = { title: form.title.value, description: form.description.value, brand_id: form.brand_id.value,
      tags: form.tags.value.split(',').map(s => s.trim()).filter(Boolean) };
    if (!form.kind.disabled) body.kind = form.kind.value;
    try { await api('PATCH', '/content/' + item, body); reload(); } catch (err) { fail(err, msg); }
  });
  $('#item-delete').addEventListener('click', () => ask({
    title: 'Delete this item?',
    intro: 'Its draft posts and media files in antro\'s library are deleted. Nothing on any platform changes.',
    ok: 'Delete', danger: true,
    run: async () => { await api('DELETE', '/content/' + item); location.href = '/content'; },
  }));

  // Post forms.
  $$('.post-form').forEach(f => f.addEventListener('submit', async e => {
    e.preventDefault();
    const msg = $('.form-msg', f);
    const push = e.submitter && e.submitter.value === 'push';
    const body = { caption: f.caption.value, settings: {} };
    if (f.title) body.title = f.title.value;
    if (f.release_at) body.release_at = f.release_at.value;
    $$('[name^="s_"]', f).forEach(i => {
      const k = i.name.slice(2);
      if (i.type === 'radio') { if (i.checked) body.settings[k] = i.value === 'yes'; }
      else if (i.type === 'checkbox') body.settings[k] = i.checked;
      else body.settings[k] = i.value;
    });
    msg.className = 'form-msg small muted'; msg.textContent = push ? 'Updating…' : 'Saving…';
    try {
      await api('PATCH', '/posts/' + f.dataset.post, body);
      if (push) await api('POST', '/posts/' + f.dataset.post + '/push');
      reload();
    } catch (err) { fail(err, msg); }
  }));

  // Post actions.
  $$('.post-card [data-act]').forEach(b => b.addEventListener('click', () => {
    const card = b.closest('.post-card'), id = card.dataset.post, name = $('h2', card).textContent;
    const act = b.dataset.act;
    if (act === 'confirm') return confirmPosts([id]);
    if (act === 'cancel') {
      const scheduled = card.dataset.state === 'scheduled_platform' || card.dataset.state === 'queued_app';
      return ask({
        title: 'Cancel ' + name + '?',
        intro: scheduled ? (b.dataset.note || 'The release is cancelled.')
          : card.dataset.state === 'uploading' ? 'The upload stops. Nothing is published.' : 'The post won\'t be sent. You can bring it back to draft later.',
        ok: 'Cancel it', danger: true,
        run: async () => { await api('POST', '/posts/' + id + '/cancel'); reload(); },
      });
    }
    const path = act === 'remove' ? ['DELETE', '/posts/' + id] : ['POST', '/posts/' + id + '/' + act];
    b.disabled = true;
    api(...path).then(reload, e => { b.disabled = false; fail(e); });
  }));

  // Add an account.
  const add = $('#add-target');
  if (add) add.addEventListener('submit', async e => {
    e.preventDefault();
    try { await api('POST', '/content/' + item + '/posts', { posts: [{ account_id: add.account.value }] }); reload(); } catch (err) { fail(err); }
  });

  // Confirm: show exactly what will happen first (docs/SPEC.md §13.3).
  const all = $('#confirm-all');
  if (all) all.addEventListener('click', () => confirmPosts(null));
  async function confirmPosts(ids) {
    let view;
    try { view = await api('GET', '/content/' + item); } catch (e) { return fail(e); }
    const list = view.posts.filter(p => p.state === 'draft' && (!ids || ids.includes(p.id)));
    const ok = list.filter(p => !(p.problems || []).some(x => x.blocking));
    ask({
      title: ok.length === 1 ? 'Confirm this post?' : 'Confirm ' + ok.length + ' posts?',
      intro: 'When you press Confirm, antro will:',
      plan: list.map(p => ({ text: p.plan, problems: (p.problems || []).filter(x => x.blocking).map(x => x.message) })),
      ok: 'Confirm', disabled: !ok.length,
      run: async () => {
        const r = await api('POST', '/content/' + item + '/confirm', { post_ids: ok.map(p => p.id) });
        const bad = r.results.filter(x => (x.problems || []).some(p => p.blocking));
        if (bad.length) alertBox(bad.map(x => x.problems[0].message).join(' '));
        reload();
      },
    });
  }

  // ask shows the confirm dialog and runs fn on OK.
  const dlg = $('#confirm-dialog');
  function ask({ title, intro, plan, ok, danger, disabled, run }) {
    $('#cd-title').textContent = title;
    $('#cd-intro').textContent = intro || '';
    const ul = $('#cd-plan');
    ul.textContent = '';
    (plan || []).forEach(p => ul.append(el('li' + (p.problems.length ? '.blocked' : ''), el('div', p.text), p.problems.length ? el('div.probs', p.problems.map(m => el('div', m))) : null)));
    const b = $('#cd-ok');
    b.textContent = ok; b.disabled = !!disabled; b.classList.toggle('danger', !!danger);
    dlg.returnValue = '';
    dlg.onclose = async () => {
      if (dlg.returnValue !== 'ok') return;
      try { await run(); } catch (e) { fail(e); }
    };
    dlg.showModal();
  }

  // Live progress while something is waiting or uploading.
  if (root.dataset.working) {
    const states = Object.fromEntries($$('.post-card').map(c => [c.dataset.post, c.dataset.state]));
    const tick = async () => {
      let v;
      try { v = await api('GET', '/content/' + item); } catch (_) { return setTimeout(tick, 5000); }
      if (v.posts.some(p => states[p.id] !== p.state)) return reload();
      v.posts.forEach(p => {
        const card = $('.post-card[data-post="' + p.id + '"]');
        if (!card || !p.progress) return;
        const pct = p.progress.total ? Math.floor(p.progress.sent * 100 / p.progress.total) : 0;
        const bar = $('.bar i', card); if (bar) bar.style.width = pct + '%';
        const t = $('[data-progress]', card); if (t) t.textContent = pct + '% · ' + window.antro.sizeMB(p.progress.sent) + ' of ' + window.antro.sizeMB(p.progress.total);
      });
      setTimeout(tick, 1500);
    };
    setTimeout(tick, 1500);
  }
})();
