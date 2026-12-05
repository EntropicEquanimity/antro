// Setup guide: the platform picker and the "I did this" buttons.
(function () {
  'use strict';
  const { $, $$, api } = window.antro;

  const save = $('#picker-save');
  if (save) save.addEventListener('click', async () => {
    const msg = $('#picker-msg');
    msg.textContent = 'Saving…';
    try {
      await api('PUT', '/prefs', { platforms: $$('input[name=platform]:checked').map(i => i.value) });
      location.reload();
    } catch (e) { msg.textContent = e.message; msg.className = 'form-msg small err'; }
  });

  $$('[data-action="published"]').forEach(b => b.addEventListener('click', async () => {
    b.disabled = true;
    try { await api('PUT', '/prefs', { google_published: true }); location.reload(); }
    catch (e) { b.disabled = false; b.textContent = e.message; }
  }));
})();
