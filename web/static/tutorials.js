/*
 * Help videos (/help/tutorials). The page works without this file: tabs,
 * filters and the player are plain links. This adds:
 *   - chapter buttons that seek the video, and the current chapter marked;
 *   - the setup checklist, remembered in this browser (localStorage), and
 *     unfolded when the address names it (#checklist).
 */
(() => {
  'use strict';
  const root = document.getElementById('tutorials');
  if (!root) return;
  const players = Array.from(root.querySelectorAll('.tut-player'));

  // Chapters: seek on click; mark the chapter playing now.
  for (const player of players) {
    const video = player.querySelector('video');
    const buttons = Array.from(player.querySelectorAll('.tut-chapters button[data-start]'));
    if (!video || !buttons.length) continue;
    const starts = buttons.map(b => Number(b.dataset.start));
    const highlight = () => {
      let current = 0;
      starts.forEach((start, i) => { if (start <= video.currentTime + 0.05) current = i; });
      buttons.forEach((b, i) => {
        if (i === current) b.setAttribute('aria-current', 'true');
        else b.removeAttribute('aria-current');
      });
    };
    buttons.forEach((button, i) => {
      button.addEventListener('click', () => {
        if (!Number.isFinite(starts[i])) return;
        video.currentTime = starts[i];
        const playing = video.play();
        if (playing && playing.catch) playing.catch(() => {});
        highlight();
      });
    });
    video.addEventListener('timeupdate', highlight);
    video.addEventListener('seeked', highlight);
    highlight();
  }

  // A link to #checklist unfolds it; browsers only scroll to the summary.
  const checklist = document.getElementById('checklist');
  const unfold = () => { if (checklist && location.hash === '#checklist') checklist.open = true; };
  window.addEventListener('hashchange', unfold);
  unfold();

  // The checklist, remembered in this browser for each signed-in user, so
  // two people sharing a computer do not see each other's ticks.
  const STORE = `fervid-tutorials-checklist-v1-user-${root.dataset.user || '0'}`;
  const boxes = Array.from(root.querySelectorAll('.tut-checklist input[type=checkbox][data-key]'));
  const progress = document.getElementById('tut-progress');
  const clear = document.getElementById('tut-clear');
  // Ticks saved before the key was per user (one shared key) move, once, to
  // the first user who opens the page here and has none of their own.
  const OLD_STORE = 'fervid-tutorials-checklist-v1';
  try {
    const old = localStorage.getItem(OLD_STORE);
    if (old !== null && localStorage.getItem(STORE) === null) {
      localStorage.setItem(STORE, old);
      localStorage.removeItem(OLD_STORE);
    }
  } catch (_) { /* storage unavailable: nothing to carry over */ }
  // Only a plain object of ticks is believed; anything else starts afresh.
  let state = {};
  try {
    const saved = JSON.parse(localStorage.getItem(STORE) || '{}');
    if (saved && typeof saved === 'object' && !Array.isArray(saved)) state = saved;
  } catch (_) { state = {}; }
  const save = () => { try { localStorage.setItem(STORE, JSON.stringify(state)); } catch (_) { /* not kept */ } };
  // The live region holds only the progress text, and it is written only
  // when it changes, so it is announced once per change. The button sits
  // outside it and is only shown or hidden, so it keeps keyboard focus.
  const update = () => {
    if (!progress || !boxes.length) return;
    const done = boxes.filter(b => b.checked).length;
    const text = `${done} of ${boxes.length} steps done${done === boxes.length ? '. Your company is set up!' : '.'}`;
    if (progress.textContent !== text) progress.textContent = text;
    if (clear) clear.hidden = done === 0;
  };
  if (clear) {
    clear.addEventListener('click', () => {
      boxes.forEach(b => { b.checked = false; });
      state = {};
      save();
      update();
      // The button hides itself; keep focus in the checklist.
      if (boxes.length) boxes[0].focus();
    });
  }
  for (const box of boxes) {
    box.checked = state[box.dataset.key] === true;
    box.addEventListener('change', () => {
      if (box.checked) state[box.dataset.key] = true;
      else delete state[box.dataset.key];
      save();
      update();
    });
  }
  update();
})();
