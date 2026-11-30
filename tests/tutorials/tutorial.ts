import fs from 'node:fs';
import path from 'node:path';
import { test, expect, type Browser, type Locator, type Page } from '@playwright/test';
import { overlayInit, FLASH_BG, type Card, type OverlayState } from './overlay';
import { titleCard, transitionCard, closingCard, shownNumber } from './cards';
import { seriesFor, type SeriesKey } from './story';
import { REPO, synthesizeAll, type Clip } from './voice';

/**
 * The tutorial engine (README.md). A video is data: a title card, scenes made
 * of `say(...)` and `act(...)` steps, and a closing card. All narration is
 * known before recording starts, so every sentence is synthesised first (with
 * its neighbours for continuity) and the recording never waits on the network.
 *
 * Timing rules, all measured by check-video.py on the finished MP4:
 *   - sentences inside one say(): SENTENCE_GAP of silence between them;
 *   - consecutive say() steps: at least BEAT_GAP of silence;
 *   - an act() starts only after the narration before it has finished, and
 *     its caption is cleared first;
 *   - scenes are separated by a transition card that is fully up for
 *     CURTAIN_HOLD, with no narration from PRE_ROLL before it to POST_ROLL after.
 */

export const SENTENCE_GAP = 0.45;
export const BEAT_GAP = 1.0;
export const FADE = 0.35;
export const CURTAIN_HOLD = Number(process.env.TUT_CURTAIN_HOLD ?? 1.6);
const PRE_ROLL = 0.5;
const POST_ROLL = 0.6;
const FLASH = 0.6;

export type Target = Locator;

export type Step = { kind: 'say'; lines: string[] } | { kind: 'do'; fn: (t: Tut) => Promise<void> };
/** Narration: one or more sentences, each its own caption and its own clip. */
export const say = (...lines: string[]): Step => ({ kind: 'say', lines });
/** Something done on screen, between narration. */
export const act = (fn: (t: Tut) => Promise<void>): Step => ({ kind: 'do', fn });

export type Scene = {
  title: string;
  /** Runs under the transition card, before the scene is revealed (e.g. open its page). */
  before?: (t: Tut) => Promise<void>;
  steps: Step[];
};

export type TutorialDef = {
  /** The file number (01–08 setup, 21–28 using). On screen it is shown as its place in the series. */
  number: number;
  /** Which series the video belongs to. Default: by number, 1–19 'setup', 21–39 'using'. */
  series?: SeriesKey;
  slug: string;
  title: string;
  /** One or two sentences for the hub page. */
  summary: string;
  /** "In this video you will…" on the title card. */
  bullets: string[];
  /** Spoken over the title card. */
  intro: string[];
  scenes: Scene[];
  /** Ticks on the closing card. */
  recap: string[];
  /** Spoken over the closing card. */
  outro: string[];
  next?: { n: number; title: string };
  /** Off camera, before recording: build the company as earlier videos left it (state.ts). */
  setup?: (page: Page) => Promise<void>;
  /** The page under the title card when recording starts. Default /login. */
  startUrl?: string;
};

type LineLog = { text: string; spoken: string; wav: string; dur: number; at: number };
type TransitionLog = { label: string; title: string; start: number; opaqueStart: number; opaqueEnd: number; end: number };

/** Small deterministic jitter for typing, so every recording types the same way. */
function jitter(seed: number) {
  let x = seed >>> 0;
  return () => {
    x = (x * 1664525 + 1013904223) >>> 0;
    return x / 2 ** 32;
  };
}

export class Tut {
  readonly page: Page;
  private readonly def: TutorialDef;
  private readonly clips: Map<string, Clip[]>;
  private t0 = 0;
  private lastSpeechEnd = -10;
  private cursor = { x: 640, y: 420 };
  private scene = 0;
  private readonly rand = jitter(7);
  readonly log = { flash: { on: 0, off: 0 }, lines: [] as LineLog[], transitions: [] as TransitionLog[], scenes: [] as { n: number; title: string; start: number }[], end: 0 };

  constructor(page: Page, def: TutorialDef, clips: Map<string, Clip[]>) {
    this.page = page;
    this.def = def;
    this.clips = clips;
  }

  /** Seconds since the sync flash went up. */
  now() {
    return (performance.now() - this.t0) / 1000;
  }

  private async waitUntil(t: number) {
    const ms = (t - this.now()) * 1000;
    if (ms > 0) await this.page.waitForTimeout(Math.round(ms));
  }

  pause(seconds: number) {
    return this.page.waitForTimeout(Math.round(seconds * 1000));
  }

  /** Changes the overlay and waits for the browser to paint it. */
  async overlay(patch: Partial<OverlayState>, glideMs = 0, instant = false) {
    await this.page.evaluate(
      ([p, g, i]) =>
        new Promise<void>((resolve) => {
          (window as unknown as { __tut: { set: (p: unknown, g: number, i: boolean) => void } }).__tut.set(p, g, i);
          requestAnimationFrame(() => requestAnimationFrame(() => resolve()));
        }),
      [patch, glideMs, instant] as const
    );
  }

  // ------------------------------------------------------------ narration

  private async speak(lines: string[]) {
    const clips = this.clips.get(lines.join('\u0000'));
    if (!clips) throw new Error(`narration not prepared: ${lines[0]}`);
    await this.waitUntil(this.lastSpeechEnd + BEAT_GAP);
    for (let i = 0; i < clips.length; i++) {
      if (i > 0) await this.waitUntil(this.lastSpeechEnd + SENTENCE_GAP);
      const c = clips[i];
      await this.overlay({ caption: c.text });
      const at = this.now();
      this.log.lines.push({ text: c.text, spoken: c.spoken, wav: c.wav, dur: c.dur, at });
      this.lastSpeechEnd = at + c.dur;
      await this.waitUntil(this.lastSpeechEnd);
    }
  }

  // ------------------------------------------------------------ pointer and keyboard

  /** Glides the visible cursor to the middle of `target` (scrolling it into view first). */
  async moveTo(target: Target, opts: { dx?: number; dy?: number } = {}) {
    await target.scrollIntoViewIfNeeded();
    const box = await target.boundingBox();
    if (!box) throw new Error('moveTo: the target has no box on screen');
    const x = Math.round(box.x + (opts.dx ?? box.width / 2));
    const y = Math.round(box.y + (opts.dy ?? box.height / 2));
    const dist = Math.hypot(x - this.cursor.x, y - this.cursor.y);
    const ms = Math.round(Math.min(1150, Math.max(520, 380 + dist * 0.75)));
    this.cursor = { x, y };
    await this.overlay({ cursor: { x, y, visible: true } }, ms);
    await Promise.all([this.page.mouse.move(x, y, { steps: 10 }), this.pause(ms / 1000)]);
    await this.pause(0.15);
  }

  /** Glide, ripple, click. Waits for any page load the click starts. */
  async click(target: Target) {
    await this.moveTo(target);
    await this.page.evaluate(() => (window as unknown as { __tut: { ripple: () => void } }).__tut.ripple());
    await this.pause(0.18);
    await target.click();
    await this.page.waitForLoadState('domcontentloaded');
    await this.pause(0.5);
  }

  /** Clicks a field and types into it at a human pace. */
  async type(target: Target, text: string) {
    await this.click(target);
    await target.fill('');
    for (const ch of text) {
      await this.page.keyboard.type(ch);
      await this.page.waitForTimeout(Math.round(70 + this.rand() * 70));
    }
    await this.pause(0.35);
  }

  /** Picks an option from a select by its visible label. */
  async select(target: Target, label: string) {
    await this.moveTo(target);
    await this.page.evaluate(() => (window as unknown as { __tut: { ripple: () => void } }).__tut.ripple());
    await target.selectOption({ label });
    await this.pause(0.6);
  }

  /** Scrolls smoothly until `target` is in the middle of its scroll area. */
  async scrollTo(target: Target, block: 'center' | 'start' | 'end' = 'center') {
    await target.evaluate((el, b) => el.scrollIntoView({ behavior: 'smooth', block: b }), block);
    await this.pause(1.0);
  }

  /** Rings every element `target` matches (until unring, a new ring, or a page load). */
  async ring(target: Target, pad = 6) {
    await this.unring();
    await target.evaluateAll((els, p) => els.forEach((el) => el.setAttribute('data-tut-ring', String(p))), pad);
    await this.pause(0.3);
  }

  async unring() {
    await this.page.evaluate(() => document.querySelectorAll('[data-tut-ring]').forEach((el) => el.removeAttribute('data-tut-ring')));
  }

  /** Goes to a page the way a viewer would not see: use it under a card. */
  async goto(url: string) {
    await this.page.goto(url);
    await this.page.waitForLoadState('domcontentloaded');
  }

  /** Shows (or swaps, without a fade if one is already up) a full-screen panel card. */
  async showPanel(card: Card) {
    await this.overlay({ panel: card });
    await this.pause(FADE);
  }

  async hidePanel() {
    await this.overlay({ panel: null });
    await this.pause(FADE);
  }

  // ------------------------------------------------------------ structure

  private async transition(label: string, title: string, before?: () => Promise<void>) {
    const n = shownNumber(seriesFor(this.def.number, this.def.series), this.def.number);
    await this.waitUntil(this.lastSpeechEnd + PRE_ROLL);
    const start = this.now();
    await this.overlay({ curtain: transitionCard(n, label, title), caption: null });
    await this.pause(FADE);
    const opaqueStart = this.now();
    await this.unring();
    if (before) await before();
    await this.waitUntil(opaqueStart + CURTAIN_HOLD);
    const opaqueEnd = this.now();
    await this.overlay({ curtain: { ...transitionCard(n, label, title), shown: false } });
    await this.pause(FADE);
    const end = this.now();
    await this.overlay({ curtain: null });
    this.log.transitions.push({ label, title, start, opaqueStart, opaqueEnd, end });
    // Nothing is said until POST_ROLL after the card has gone.
    this.lastSpeechEnd = Math.max(this.lastSpeechEnd, end + POST_ROLL - BEAT_GAP);
    return start;
  }

  async run() {
    const d = this.def;
    const s = seriesFor(d.number, d.series);
    // Sync flash: make-tutorial.py finds it in the video and lines the audio up on it.
    await this.overlay({ panel: titleCard(s, d.number, d.title, d.bullets), flash: true, chapter: null, caption: null }, 0, true);
    this.t0 = performance.now();
    this.log.flash.on = 0;
    await this.pause(FLASH);
    await this.overlay({ flash: false });
    this.log.flash.off = this.now();
    this.log.scenes.push({ n: 0, title: d.title, start: 0 });
    this.lastSpeechEnd = this.now() - BEAT_GAP + 1.2;

    await this.speak(d.intro);

    for (const [i, scene] of d.scenes.entries()) {
      this.scene = i + 1;
      const label = `Step ${this.scene}`;
      const start = await this.transition(label, scene.title, async () => {
        await this.overlay({ panel: null, caption: null, chapter: `Video ${shownNumber(s, d.number)} · Step ${this.scene} — ${scene.title}` }, 0, true);
        if (scene.before) await scene.before(this);
      });
      this.log.scenes.push({ n: this.scene, title: scene.title, start });
      for (const step of scene.steps) {
        if (step.kind === 'say') await this.speak(step.lines);
        else {
          await this.waitUntil(this.lastSpeechEnd + 0.4);
          // The caption leaves with its sentence: an action never runs under an old line.
          await this.overlay({ caption: null });
          await step.fn(this);
        }
      }
    }

    const start = await this.transition('Recap', 'What you did, and what comes next', async () => {
      await this.overlay({ panel: closingCard(s, d.number, d.recap, d.next), chapter: null, caption: null }, 0, true);
    });
    this.log.scenes.push({ n: d.scenes.length + 1, title: 'Recap', start });
    await this.speak(d.outro);
    await this.pause(2.5);
    this.log.end = this.now();
  }
}

/** Every say() in speaking order: the title card's, each scene's, the closing card's. */
function narrationBlocks(def: TutorialDef): string[][] {
  const blocks: string[][] = [def.intro];
  for (const s of def.scenes) for (const st of s.steps) if (st.kind === 'say') blocks.push(st.lines);
  blocks.push(def.outro);
  return blocks;
}

export const runDir = (slug: string) => path.join(REPO, 'output/tutorials/runs', slug);

/** Registers the Playwright test that records one tutorial. */
export function defineTutorial(def: TutorialDef) {
  test(`${String(def.number).padStart(2, '0')} · ${def.title}`, async ({ browser, baseURL }) => {
    test.setTimeout(20 * 60_000);
    const series = seriesFor(def.number, def.series); // fails before any paid narration
    const dir = runDir(def.slug);
    fs.rmSync(dir, { recursive: true, force: true });
    fs.mkdirSync(dir, { recursive: true });

    // 1. All narration first, in speaking order, so neighbours can be sent along.
    const blocks = narrationBlocks(def);
    const clips = await synthesizeAll(blocks.flat(), def.slug);
    const byBlock = new Map<string, Clip[]>();
    let k = 0;
    for (const b of blocks) {
      byBlock.set(b.join('\u0000'), clips.slice(k, k + b.length));
      k += b.length;
    }

    // 2. Off camera: the company as the earlier videos left it.
    if (def.setup) await offCamera(browser, baseURL!, def.setup);

    // 3. On camera.
    const context = await browser.newContext({
      baseURL,
      viewport: { width: 1280, height: 800 },
      deviceScaleFactor: 1,
      recordVideo: { dir: path.join(dir, 'raw'), size: { width: 1280, height: 800 } }
    });
    await context.addInitScript(overlayInit, { flash: FLASH_BG });
    const page = await context.newPage();
    await page.goto(def.startUrl ?? '/login');
    await page.waitForLoadState('networkidle');
    await page.waitForTimeout(800);
    const tut = new Tut(page, def, byBlock);
    try {
      await tut.run();
    } finally {
      const video = page.video();
      await context.close();
      if (video) await video.saveAs(path.join(dir, 'video.webm'));
      fs.rmSync(path.join(dir, 'raw'), { recursive: true, force: true });
    }
    fs.writeFileSync(
      path.join(dir, 'timeline.json'),
      JSON.stringify(
        {
          series: series.key, seriesTitle: series.title,
          number: def.number, slug: def.slug, title: def.title, summary: def.summary, bullets: def.bullets,
          recap: def.recap, next: def.next ?? null, sentenceGap: SENTENCE_GAP, beatGap: BEAT_GAP, ...tut.log
        },
        null,
        2
      )
    );
    console.log(`[tutorial] recorded ${def.slug}: ${tut.log.end.toFixed(1)} s → ${dir}`);
  });
}

/** Runs `fn` in a fresh, unrecorded browser window. */
export async function offCamera(browser: Browser, baseURL: string, fn: (page: Page) => Promise<void>) {
  const context = await browser.newContext({ baseURL, viewport: { width: 1280, height: 800 } });
  try {
    await fn(await context.newPage());
  } finally {
    await context.close();
  }
}

export { expect };
