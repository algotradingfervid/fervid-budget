import { TRANSITION_BG, type Card } from './overlay';
import { series as story, type Series } from './story';

/**
 * The full-screen cards, as HTML strings for the overlay (overlay.ts). Same
 * look in every video: the app's cream and rust, a serif heading. Transition
 * cards alone use TRANSITION_BG, which check-video.py measures.
 */

const CREAM = '#f4efe8';
const RUST = '#a83a1f';
const INK = '#221d19';
const MUTED = '#6b625a';
// Single quotes only: this goes inside style="…" attributes.
const SERIF = "Georgia,'Times New Roman',serif";

const esc = (s: string) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');

const frame = (inner: string, width = 860) =>
  `<div style="width:${width}px;max-width:calc(100vw - 80px);color:${INK};font-family:inherit">${inner}</div>`;

const eyebrow = (s: string) =>
  `<div style="font-weight:700;font-size:13px;line-height:1;letter-spacing:.14em;text-transform:uppercase;color:${RUST};margin-bottom:14px">${esc(s)}</div>`;

/** A video's number as the viewer sees it: its place in its series (video 21 is 1 of 8). */
export const shownNumber = (s: Series, n: number) => n - s.first + 1;

/** Opening card: series, video number and title, and what the viewer will learn. */
export function titleCard(s: Series, n: number, title: string, bullets: string[]): Card {
  const items = bullets
    .map((b) => `<li style="margin:0 0 10px;padding-left:28px;position:relative"><span style="position:absolute;left:0;top:1px;color:${RUST};font-weight:700">✓</span>${esc(b)}</li>`)
    .join('');
  const html = frame(`
    ${eyebrow(s.title)}
    <div style="font-weight:600;font-size:18px;line-height:1.2;color:${MUTED};margin-bottom:6px">Video ${shownNumber(s, n)} of ${s.count}</div>
    <div style="font:700 46px/1.12 ${SERIF};margin-bottom:30px">${esc(title)}</div>
    <div style="height:3px;width:72px;background:${RUST};margin-bottom:26px"></div>
    <div style="font-weight:600;font-size:15px;line-height:1;color:${MUTED};margin-bottom:14px">In this video you will</div>
    <ul style="list-style:none;margin:0;padding:0;font-weight:500;font-size:20px;line-height:1.4">${items}</ul>
    <div style="margin-top:34px;font-weight:500;font-size:14px;line-height:1;color:${MUTED}">DOSA · ${esc(story.company)}</div>`);
  return { html, bg: CREAM, shown: true };
}

/** The card between two scenes (n as shown on screen). No narration plays while it is up. */
export function transitionCard(n: number, label: string, title: string): Card {
  const html = `<div style="text-align:center;color:#fff;font-family:inherit">
    <div style="font-weight:600;font-size:14px;line-height:1;letter-spacing:.16em;text-transform:uppercase;color:#f0a13c;margin-bottom:18px">Video ${n} · ${esc(label)}</div>
    <div style="font:700 44px/1.15 ${SERIF};max-width:900px">${esc(title)}</div></div>`;
  return { html, bg: TRANSITION_BG, shown: true };
}

export type ListItem = { title: string; text: string; tag?: string };

/**
 * A heading and a numbered list, one item optionally lit (`active`). Used for
 * explainers ("raise → approve → pay → track") and the setup roadmap.
 */
export function listCard(o: { eyebrow: string; heading: string; items: ListItem[]; active?: number; columns?: 1 | 2 }): Card {
  const items = o.items
    .map((it, i) => {
      const on = i === o.active;
      return `<div style="display:flex;gap:14px;align-items:flex-start;padding:12px 16px;border-radius:12px;transition:all .3s;
        background:${on ? '#fff' : 'transparent'};box-shadow:${on ? '0 4px 18px rgba(80,40,20,.12)' : 'none'};
        border:2px solid ${on ? RUST : 'transparent'};opacity:${o.active === undefined || on ? 1 : 0.55}">
        <div style="flex:none;width:34px;height:34px;border-radius:50%;background:${on ? RUST : '#e4d9cc'};color:${on ? '#fff' : INK};
          font-weight:700;font-size:15px;line-height:34px;text-align:center">${esc(it.tag ?? String(i + 1))}</div>
        <div><div style="font-weight:700;font-size:19px;line-height:1.25;margin-bottom:3px">${esc(it.title)}</div>
        <div style="font-weight:400;font-size:15px;line-height:1.4;color:${MUTED}">${esc(it.text)}</div></div></div>`;
    })
    .join('');
  const cols = o.columns === 2 ? 'grid-template-columns:1fr 1fr;column-gap:18px' : 'grid-template-columns:1fr';
  const html = frame(`
    ${eyebrow(o.eyebrow)}
    <div style="font:700 36px/1.15 ${SERIF};margin-bottom:22px">${esc(o.heading)}</div>
    <div style="display:grid;${cols};row-gap:6px">${items}</div>`, 980);
  return { html, bg: CREAM, shown: true };
}

/** Closing card: what was done, and what comes next. */
export function closingCard(s: Series, n: number, recap: string[], next?: { n: number; title: string }): Card {
  const items = recap
    .map((b) => `<li style="margin:0 0 10px;padding-left:28px;position:relative"><span style="position:absolute;left:0;top:1px;color:${RUST};font-weight:700">✓</span>${esc(b)}</li>`)
    .join('');
  const nextLine = next
    ? `<div style="margin-top:30px;padding:16px 20px;border-radius:12px;background:#fff;border:1px solid #e4d9cc;font-weight:600;font-size:19px;line-height:1.35">
        <span style="color:${RUST}">Next:</span> Video ${shownNumber(s, next.n)} — ${esc(next.title)}</div>`
    : `<div style="margin-top:30px;font-weight:600;font-size:19px;line-height:1.35;color:${RUST}">That completes the series: ${esc(s.title)}.</div>`;
  const html = frame(`
    ${eyebrow(`${s.title} · Video ${shownNumber(s, n)} · Recap`)}
    <div style="font:700 40px/1.15 ${SERIF};margin-bottom:24px">What you did in this video</div>
    <ul style="list-style:none;margin:0;padding:0;font-weight:500;font-size:20px;line-height:1.4">${items}</ul>
    ${nextLine}`);
  return { html, bg: CREAM, shown: true };
}
