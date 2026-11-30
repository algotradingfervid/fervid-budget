/**
 * What the tutorial draws on top of the app: a cursor, a caption bar, a small
 * chapter label, a highlight ring and full-screen cards (title, transition,
 * explainer, roadmap, closing). It is installed with context.addInitScript, so it is
 * rebuilt at the very start of every page load from the state kept in
 * sessionStorage: a navigation under a card, or mid-sentence, shows no flash.
 * The layer hangs off <html>, outside <body>, so htmx swaps never touch it.
 *
 * The engine changes it only through window.__tut.set(patch).
 */

export type Card = { html: string; bg: string; shown: boolean };

export type OverlayState = {
  caption: string | null;
  chapter: string | null;
  cursor: { x: number; y: number; visible: boolean };
  /** A full-screen card under the transitions: title, explainer, roadmap, closing (cards.ts). */
  panel: Card | null;
  /** The transition card, drawn over everything else. */
  curtain: Card | null;
  /** Sync flash: solid magenta over everything (make-tutorial.py finds it). */
  flash: boolean;
};

/** The colour the transition cards fill the screen with; check-video.py looks for it. */
export const TRANSITION_BG = '#15233d';
export const FLASH_BG = '#ff00ff';

/** Runs in the page (serialised by Playwright): keep it self-contained. */
export function overlayInit(consts: { flash: string }) {
  const KEY = 'fervid-tutorial-overlay';
  const w = window as unknown as Record<string, unknown>;
  if (w.__tut) return;

  const initial = {
    caption: null,
    chapter: null,
    cursor: { x: 640, y: 420, visible: true },
    panel: null,
    curtain: null,
    flash: false
  };
  let state: OverlayState;
  try {
    state = JSON.parse(sessionStorage.getItem(KEY) || 'null') || initial;
  } catch {
    state = initial as OverlayState;
  }

  const css = `
  #tut-layer{position:fixed;inset:0;z-index:2147483646;pointer-events:none;font-family:"Segoe UI",system-ui,-apple-system,sans-serif}
  .tut-ovcard{position:fixed;inset:0;opacity:0;transition:opacity .35s ease;display:flex;align-items:center;justify-content:center}
  .tut-ovcard.on{opacity:1}
  #tut-flash{position:fixed;inset:0;background:${consts.flash};display:none}
  #tut-caption{position:fixed;left:50%;bottom:14px;transform:translateX(-50%);max-width:760px;width:max-content;
    background:rgba(22,20,18,.80);color:#fff;font-weight:500;font-size:15px;line-height:1.4;padding:7px 14px;border-radius:8px;
    text-align:center;box-shadow:0 2px 10px rgba(0,0,0,.18);transition:opacity .2s ease;opacity:0}
  #tut-caption.on{opacity:1}
  #tut-chapter{position:fixed;top:4px;right:12px;font-weight:600;font-size:11px;line-height:18px;letter-spacing:.02em;color:#5b524b;
    background:rgba(255,253,250,.86);border:1px solid rgba(0,0,0,.08);border-radius:9px;padding:0 9px;opacity:0;transition:opacity .3s}
  #tut-chapter.on{opacity:1}
  .tut-ring{position:fixed;border:3px solid #f0a13c;border-radius:10px;box-shadow:0 0 0 4px rgba(240,161,60,.22),0 0 18px rgba(240,161,60,.35);
    transition:all .25s ease;display:none}
  #tut-cursor{position:fixed;left:0;top:0;width:26px;height:26px;will-change:transform;filter:drop-shadow(0 2px 2px rgba(0,0,0,.35))}
  .tut-ripple{position:fixed;width:14px;height:14px;margin:-7px 0 0 -7px;border-radius:50%;border:3px solid #f0a13c;
    animation:tut-ripple .6s ease-out forwards}
  @keyframes tut-ripple{from{transform:scale(.4);opacity:1}to{transform:scale(3.2);opacity:0}}`;

  function build() {
    if (document.getElementById('tut-layer')) return;
    const root = document.documentElement;
    if (!root) return;
    const style = document.createElement('style');
    style.id = 'tut-style';
    style.textContent = css;
    const layer = document.createElement('div');
    layer.id = 'tut-layer';
    layer.innerHTML =
      '<div id="tut-panel" class="tut-ovcard"></div><div id="tut-chapter"></div>' +
      '<svg id="tut-cursor" viewBox="0 0 26 26"><path d="M3 2 L3 21 L8.2 16.2 L11.6 24 L15 22.5 L11.7 14.9 L18.8 14.6 Z" fill="#fff" stroke="#1b1b1b" stroke-width="1.6" stroke-linejoin="round"/></svg>' +
      '<div id="tut-curtain" class="tut-ovcard"></div><div id="tut-caption"></div><div id="tut-flash"></div>';
    root.appendChild(style);
    root.appendChild(layer);
    render(true);
  }

  const $ = (id: string) => document.getElementById(id) as HTMLElement | null;
  const drawn: Record<string, string> = {};

  function drawCard(id: string, card: Card | null, instant: boolean) {
    const el = $(id);
    if (!el) return;
    if (card && drawn[id] !== card.html) {
      el.innerHTML = card.html;
      drawn[id] = card.html;
    }
    if (card) el.style.background = card.bg;
    if (instant) el.style.transition = 'none';
    el.classList.toggle('on', !!card && card.shown);
    if (instant) {
      void el.offsetWidth;
      el.style.transition = '';
    }
  }

  function render(instant: boolean) {
    if (!$('tut-panel')) return;
    drawCard('tut-panel', state.panel, instant);
    drawCard('tut-curtain', state.curtain, instant);
    const curtain = !!(state.curtain && state.curtain.shown);
    const panel = !!(state.panel && state.panel.shown);
    const cap = $('tut-caption')!;
    if (state.caption) cap.textContent = state.caption;
    cap.classList.toggle('on', !!state.caption && !curtain);
    const ch = $('tut-chapter')!;
    if (state.chapter) ch.textContent = state.chapter;
    ch.classList.toggle('on', !!state.chapter && !curtain && !panel);
    const cur = $('tut-cursor')!;
    cur.style.transform = `translate(${state.cursor.x - 3}px, ${state.cursor.y - 2}px)`;
    cur.style.display = state.cursor.visible && !curtain && !panel ? 'block' : 'none';
    $('tut-flash')!.style.display = state.flash ? 'block' : 'none';
  }

  // Highlight rings follow every element marked data-tut-ring, through scrolling.
  function rings() {
    const layer = $('tut-layer');
    if (layer) {
      const els = Array.from(document.querySelectorAll('[data-tut-ring]')) as HTMLElement[];
      const have = Array.from(layer.querySelectorAll('.tut-ring')) as HTMLElement[];
      while (have.length < els.length) {
        const r = document.createElement('div');
        r.className = 'tut-ring';
        layer.insertBefore(r, $('tut-chapter'));
        have.push(r);
      }
      have.forEach((r, i) => {
        const el = els[i];
        if (!el) {
          r.style.display = 'none';
          return;
        }
        const b = el.getBoundingClientRect();
        const pad = Number(el.getAttribute('data-tut-ring')) || 6;
        r.style.display = 'block';
        r.style.left = `${b.left - pad}px`;
        r.style.top = `${b.top - pad}px`;
        r.style.width = `${b.width + pad * 2}px`;
        r.style.height = `${b.height + pad * 2}px`;
      });
    }
    requestAnimationFrame(rings);
  }

  const api = {
    /** `glideMs` animates the cursor; `instant` changes cards without a fade. */
    set(patch: Partial<OverlayState>, glideMs?: number, instant?: boolean) {
      state = { ...state, ...patch };
      try {
        sessionStorage.setItem(KEY, JSON.stringify(state));
      } catch {
        // sessionStorage unavailable (about:blank): state lives in memory only
      }
      const cur = $('tut-cursor');
      if (cur) cur.style.transition = glideMs ? `transform ${glideMs}ms cubic-bezier(.45,.05,.25,1)` : 'none';
      render(!!instant);
    },
    ripple() {
      const layer = $('tut-layer');
      if (!layer) return;
      const r = document.createElement('div');
      r.className = 'tut-ripple';
      r.style.left = `${state.cursor.x}px`;
      r.style.top = `${state.cursor.y}px`;
      layer.appendChild(r);
      setTimeout(() => r.remove(), 700);
    },
  };
  w.__tut = api;

  if (document.documentElement) build();
  else new MutationObserver((_m, o) => { if (document.documentElement) { o.disconnect(); build(); } }).observe(document, { childList: true });
  document.addEventListener('DOMContentLoaded', build);
  requestAnimationFrame(rings);
}
