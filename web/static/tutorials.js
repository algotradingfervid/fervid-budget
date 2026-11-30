/*
 * Setup videos (/help/tutorials). The page works without this file: each
 * video's player is a section whose id is its number, shown by CSS :target.
 * This adds:
 *   - chapter buttons that seek the video, and the current chapter marked;
 *   - focus on the opened video's title, the matching card marked, and any
 *     other video paused when another one opens;
 *   - the setup checklist, remembered in this browser (localStorage).
 */
(() => {
  'use strict';
  const root = document.getElementById('tutorials');
  if (!root) return;
  const players = Array.from(root.querySelectorAll('.tut-player'));
  const cards = Array.from(root.querySelectorAll('a.tut-card'));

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

  // Opening a video (#01 … #NN): pause the others, mark its card, and move
  // focus to its title so keyboard and screen-reader users land on it.
  const route = focus => {
    const id = decodeURIComponent(location.hash.slice(1));
    const open = players.find(p => p.id === id) || null;
    for (const player of players) {
      const video = player.querySelector('video');
      if (player !== open && video && !video.paused) video.pause();
    }
    for (const card of cards) {
      if (open && card.dataset.id === id) card.setAttribute('aria-current', 'true');
      else card.removeAttribute('aria-current');
    }
    if (open) {
      const video = open.querySelector('video');
      if (video && video.preload === 'none') video.preload = 'metadata';
      if (focus) open.querySelector('h2')?.focus({preventScroll: true});
    }
  };
  window.addEventListener('hashchange', () => route(true));
  route(true);

  // The checklist, remembered in this browser.
  const STORE = 'fervid-tutorials-checklist-v1';
  const boxes = Array.from(root.querySelectorAll('.tut-checklist input[type=checkbox][data-key]'));
  const progress = document.getElementById('tut-progress');
  let state = {};
  try { state = JSON.parse(localStorage.getItem(STORE) || '{}') || {}; } catch (_) { state = {}; }
  const save = () => { try { localStorage.setItem(STORE, JSON.stringify(state)); } catch (_) { /* not kept */ } };
  const update = () => {
    if (!progress) return;
    const done = boxes.filter(b => b.checked).length;
    progress.textContent = `${done} of ${boxes.length} steps done${done === boxes.length ? '. Your company is set up!' : '.'}`;
    if (done) {
      const clear = document.createElement('button');
      clear.type = 'button';
      clear.className = 'btn outline';
      clear.textContent = 'Clear all ticks';
      clear.addEventListener('click', () => {
        boxes.forEach(b => { b.checked = false; });
        state = {};
        save();
        update();
      });
      progress.append(' ', clear);
    }
  };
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
