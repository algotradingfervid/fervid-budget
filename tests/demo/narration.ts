import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import type { Page } from '@playwright/test';

/**
 * Shared pieces of the narrated demo recordings (see README.md).
 *
 * Each caption is drawn on the page as a bar, spoken with macOS `say`, and the
 * page waits for the sentence to finish. The clip's start time is logged to
 * cues.json so make-video.py can lay the voice under the Playwright video.
 *
 * Paths are anchored to the repository root, never to the process's working
 * directory, so a run started from anywhere writes to the same place.
 */

const REPO = path.resolve(__dirname, '../..');

export const pause = (page: Page, ms = 1600) => page.waitForTimeout(ms);

export async function signOut(page: Page) {
  await page.context().clearCookies();
}

export async function scrollTo(page: Page, selector: string) {
  await page.locator(selector).first().scrollIntoViewIfNeeded();
  await pause(page, 900);
}

type Cue = { at: number; file: string; dur: number; text: string };

export class Narrator {
  /** output/playwright/demo/<slug>/narration — one folder per spec. */
  readonly dir: string;
  private t0 = Date.now();
  private readonly cues: Cue[] = [];

  /** `strip` is the run suffix on people's names; it is never spoken. */
  constructor(slug: string, private readonly strip = '') {
    this.dir = path.join(REPO, 'output/playwright/demo', slug, 'narration');
  }

  /** Call as the test body starts: cue times are measured from here. */
  start() {
    this.t0 = Date.now();
  }

  private speak(text: string): { file: string; dur: number } {
    fs.mkdirSync(this.dir, { recursive: true });
    const file = path.join(this.dir, `cue-${String(this.cues.length).padStart(2, '0')}.aiff`);
    execFileSync('say', ['-v', process.env.DEMO_VOICE ?? 'Aman', '-r', '172', '-o', file, text]);
    const info = execFileSync('afinfo', [file]).toString();
    const dur = Number(/estimated duration: ([\d.]+)/.exec(info)?.[1] ?? '3');
    return { file, dur };
  }

  /** A caption bar pinned to the foot of the page, spoken aloud. */
  async caption(page: Page, step: string, text: string) {
    await page.evaluate(
      ([s, t]) => {
        document.getElementById('demo-caption')?.remove();
        const bar = document.createElement('div');
        bar.id = 'demo-caption';
        bar.style.cssText =
          'position:fixed;left:50%;bottom:18px;transform:translateX(-50%);z-index:99999;max-width:900px;' +
          'background:rgba(24,22,20,.92);color:#fff;font:600 16px/1.4 system-ui,sans-serif;padding:12px 18px;' +
          'border-radius:10px;box-shadow:0 6px 24px rgba(0,0,0,.3);pointer-events:none';
        // On a phone-width page the bar would shrink to half the screen.
        if (window.innerWidth < 600) bar.style.width = 'calc(100vw - 24px)';
        bar.innerHTML = `<span style="color:#f0b45a;margin-right:8px">${s}</span>${t}`;
        document.body.appendChild(bar);
      },
      [step, text]
    );
    let spoken = text.replace(/[“”]/g, '');
    if (this.strip) spoken = spoken.split(` ${this.strip}`).join('');
    const clip = this.speak(spoken);
    this.cues.push({ at: (Date.now() - this.t0) / 1000, ...clip, text: spoken });
    await pause(page, Math.round(clip.dur * 1000) + 700);
  }

  /** Outlines every match for a moment, to point at what the caption names. */
  async highlight(page: Page, selector: string) {
    await page.locator(selector).evaluateAll((els) => {
      for (const el of els as HTMLElement[]) {
        el.style.outline = '3px solid #f0b45a';
        el.style.outlineOffset = '3px';
        el.style.borderRadius = '6px';
      }
    });
  }

  /** Writes cues.json; call as the last line of the test body. */
  save() {
    fs.mkdirSync(this.dir, { recursive: true });
    const file = path.join(this.dir, 'cues.json');
    fs.writeFileSync(file, JSON.stringify({ bodyMs: Date.now() - this.t0, cues: this.cues }, null, 2));
    return file;
  }
}
