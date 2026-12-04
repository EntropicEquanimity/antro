// Shared on every page: the header's Restart and Quit buttons.
(function () {
  'use strict';
  const $ = s => document.querySelector(s);
  const dlg = $('#sys-dialog');
  if (!dlg) return;

  const actions = {
    restart: {
      title: 'Restart antro?', text: 'antro stops and starts again in the background. This page reloads when it is back.',
      ok: 'Restart', path: '/system/restart',
      ovTitle: 'Restarting antro…', ovText: 'This page reloads when antro is back, usually within a few seconds.'
    },
    quit: {
      title: 'Quit antro?', text: 'antro stops until you start it again from the desktop shortcut. It also starts by itself the next time you sign in to Windows, if you set that up.',
      ok: 'Quit', path: '/system/stop',
      ovTitle: 'antro has stopped', ovText: 'Start it again with the antro shortcut on your desktop. You can close this tab.'
    }
  };
  let pending = null;

  async function health() {
    try {
      const r = await fetch('/api/v1/health', { cache: 'no-store' });
      return r.ok ? await r.json() : null;
    } catch (_) { return null; }
  }
  function overlay(title, text) {
    $('#sys-ov-title').textContent = title;
    $('#sys-ov-text').textContent = text;
    $('#sys-overlay').classList.remove('hidden');
  }
  const sleep = ms => new Promise(r => setTimeout(r, ms));

  function ask(name) {
    pending = name;
    const a = actions[name];
    $('#sys-title').textContent = a.title;
    $('#sys-text').textContent = a.text;
    $('#sys-ok').textContent = a.ok;
    dlg.showModal();
  }
  $('#sys-restart').addEventListener('click', () => ask('restart'));
  $('#sys-quit').addEventListener('click', () => ask('quit'));

  dlg.addEventListener('close', async () => {
    if (dlg.returnValue !== 'ok' || !pending) return;
    const name = pending, a = actions[name];
    pending = null;
    const before = await health();
    try {
      const r = await fetch('/api/v1' + a.path, { method: 'POST' });
      if (!r.ok) throw new Error(r.statusText);
    } catch (e) {
      overlay('Could not ' + name + ' antro', String(e.message || e));
      return;
    }
    overlay(a.ovTitle, a.ovText);
    if (name !== 'restart') return;
    // Each start has a new instance id, so wait for a different one.
    const old = before && before.instance;
    for (let i = 0; i < 180; i++) {
      await sleep(500);
      const h = await health();
      if (h && h.instance && h.instance !== old) { location.reload(); return; }
    }
    overlay('antro did not come back', 'Start it again with the antro shortcut on your desktop. The log is in %APPDATA%\\antro\\logs.');
  });
})();
